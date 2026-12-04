import { t, tk } from '../../../shared/i18nCore.ts';
import type { NavigationIntent } from '../../../shared/navigation.ts';
import { diagnosticLabel, formatDiagnosticLocation, targetStatus } from '../../../shared/presentation.ts';
import type { StatusTone } from '../../../ui/primitives/Status.tsx';

export type ConfigRefLike = { kind: string; id: string };
export type ConfigTargetLike = { id: string; format: string };
export type ConfigGroupLike = {
  id: string;
  name: string;
  mode: string;
  members?: ConfigRefLike[] | null;
  selected?: ConfigRefLike | null;
};
export type ConfigRoutingRuleLike = {
  id: string;
  name: string;
  ruleSetIds?: string[] | null;
  outboundHint?: string;
  isFinal: boolean;
};
export type ConfigResolverLike = {
  id: string;
  name: string;
  protocol: string;
  address: string;
  bootstrapId?: string;
  outboundReq?: string;
};
export type ConfigMatchLike = { ruleSetId: string; resolverId: string };
export type ConfigDNSDefinitionLike = {
  enabled: boolean;
  resolvers?: ConfigResolverLike[] | null;
  matches?: ConfigMatchLike[] | null;
  defaultResolverId?: string;
};

/** Workspace-level routing policy shape consumed by presentation helpers. */
export type RoutingPolicyLike = {
  id: string;
  name: string;
  mode: string;
  localRules?: ConfigRoutingRuleLike[] | null;
  subscriptionRules?: ConfigRoutingRuleLike[] | null;
  origin?: { sourceConfigId?: string; originId?: string } | null;
};

/** Workspace-level DNS policy shape consumed by presentation helpers. */
export type DnsPolicyLike = {
  id: string;
  name: string;
  mode: string;
  localDns: ConfigDNSDefinitionLike;
  subscriptionDns: ConfigDNSDefinitionLike;
  origin?: { sourceConfigId?: string; originId?: string } | null;
};

export type ConfigLike = {
  id: string;
  name: string;
  revision: string;
  scope?: ConfigRefLike[] | null;
  groups?: ConfigGroupLike[] | null;
  routingPolicyRef?: string;
  categoryBindings?: Record<string, ConfigRefLike | undefined> | null;
  dnsPolicyRef?: string;
  resolverOutboundBindings?: Record<string, ConfigRefLike | undefined> | null;
  targets?: ConfigTargetLike[] | null;
};

export type ConfigTreeNodeLike = {
  id: string;
  name: string;
  managed: boolean;
  missing: boolean;
};

export type ConfigTreeSourceLike = {
  id: string;
  name: string;
  remote: boolean;
  managed: boolean;
  missing: boolean;
  nodes?: ConfigTreeNodeLike[] | null;
};

export type ConfigTreeMemberLike = {
  groupId: string;
  target: ConfigRefLike;
  invalidatedAt?: string;
};

export type ConfigTreeLike = {
  remote?: boolean;
  hasOrigin?: boolean;
  routingMode?: string;
  dnsMode?: string;
  localRouting?: ConfigRoutingRuleLike[] | null;
  localDns?: ConfigDNSDefinitionLike | null;
  sources?: ConfigTreeSourceLike[] | null;
  members?: ConfigTreeMemberLike[] | null;
};

export type DiagnosticLike = {
  id?: string;
  code: string;
  severity?: string;
  subject?: string;
  subjectId?: string;
  targetId?: string;
  fieldPath?: string;
  field?: string;
  reason?: string;
  impact?: string;
  action?: string;
  time?: string;
};

export type ArtifactLike = {
  state?: string;
  digest?: string;
  lastSuccess?: string;
  diagnostics?: DiagnosticLike[] | null;
  readError?: boolean;
};

export type SubscriptionLike = {
  state?: string;
  port?: number;
  diagnostic?: DiagnosticLike | null;
};

export type TargetHealthState = 'ready' | 'warning' | 'pending' | 'error';

export type TargetHealthSummary = {
  id: string;
  format: string;
  label: string;
  state: TargetHealthState;
  tone: StatusTone;
  shortLabel: string;
  tooltip: string;
  diagnosticCount: number;
};

export type ConfigurationSummary = {
  id: string;
  name: string;
  revision: string;
  isRemote: boolean;
  hasOrigin: boolean;
  sourceCount: number;
  nodeCount: number;
  groupCount: number;
  routingSummary: string;
  dnsSummary: string;
  targets: TargetHealthSummary[];
  hasIssues: boolean;
};

function targetToneForHealth(state: TargetHealthState): StatusTone {
  switch (state) {
    case 'ready':
      return 'success';
    case 'warning':
      return 'warning';
    case 'error':
      return 'error';
    case 'pending':
      return 'neutral';
  }
}

export type EffectiveRule = { rule: ConfigRoutingRuleLike; layer: 'local' | 'subscription' };

/**
 * Mirrors the backend policy projection so the UI can show what will really be
 * compiled without inventing a second source of truth.
 */
export function effectiveRoutingRules(policy?: RoutingPolicyLike | null): EffectiveRule[] {
  if (!policy) return [];
  const local = policy.localRules ?? [];
  const subscription = policy.subscriptionRules ?? [];
  switch (policy.mode) {
    case 'follow':
      return subscription.map((rule) => ({ rule, layer: 'subscription' }));
    case 'overlay':
      return [
        ...local.map((rule) => ({ rule, layer: 'local' as const })),
        ...subscription.map((rule) => ({ rule, layer: 'subscription' as const })),
      ];
    case 'replace':
    default:
      return local.map((rule) => ({ rule, layer: 'local' }));
  }
}

export type EffectiveDns = { definition: ConfigDNSDefinitionLike; layer: 'local' | 'subscription' };

export function effectiveDnsDefinition(policy?: DnsPolicyLike | null): EffectiveDns | null {
  if (!policy) return null;
  const empty: ConfigDNSDefinitionLike = { enabled: false, resolvers: [], matches: [], defaultResolverId: '' };
  if (policy.mode === 'follow') {
    return { definition: policy.subscriptionDns ?? empty, layer: 'subscription' };
  }
  return { definition: policy.localDns ?? empty, layer: 'local' };
}

function modeLabel(mode: string, hasOrigin: boolean): string {
  switch (mode) {
    case 'follow':
      return t(hasOrigin ? 'cfg.owned.policy.follow' : 'cfg.config.dns.nativeDefault');
    case 'overlay':
      return t('cfg.owned.policy.overlay');
    case 'local':
      return t('cfg.owned.policy.localDns');
    case 'replace':
      return t('cfg.owned.policy.replace');
    default:
      return t('cfg.config.routing.unset');
  }
}

export function buildConfigurationSummary(
  cfg: ConfigLike,
  tree?: ConfigTreeLike | null,
  artifactByTargetId: Record<string, ArtifactLike | undefined> = {},
  formatLabels: Record<string, string> = {},
  routingPolicy?: RoutingPolicyLike | null,
  dnsPolicy?: DnsPolicyLike | null,
): ConfigurationSummary {
  const scope = cfg.scope ?? [];
  const treeSources = tree?.sources ?? null;
  const sourceCount = treeSources
    ? treeSources.filter((src) => !src.missing).length
    : scope.filter((ref) => ref.kind === 'source').length;
  const nodeCount = treeSources
    ? treeSources
        .filter((src) => !src.missing)
        .reduce((sum, src) => sum + (src.nodes ?? []).filter((node) => !node.missing).length, 0)
    : scope.filter((ref) => ref.kind === 'node').length;
  const groupCount = (cfg.groups ?? []).length;

  const routingSummary = !cfg.routingPolicyRef
    ? t('cfg.config.summary.routingUnbound')
    : !routingPolicy
      ? t('cfg.config.summary.routingMissing')
      : t('cfg.config.summary.routingPolicy', {
          name: routingPolicy.name,
          count: effectiveRoutingRules(routingPolicy).length,
        });

  const dnsSummary = !cfg.dnsPolicyRef
    ? t('cfg.config.dns.nativeDefault')
    : !dnsPolicy
      ? t('cfg.config.summary.dnsMissing')
      : t('cfg.config.summary.dnsPolicy', {
          name: dnsPolicy.name,
          count: (effectiveDnsDefinition(dnsPolicy)?.definition.resolvers ?? []).length,
        });

  const targets: TargetHealthSummary[] = (cfg.targets ?? []).map((target) => {
    const label = formatLabels[target.format] ?? target.format;
    const artifact = artifactByTargetId[target.id];
    const diagnostics = artifact?.diagnostics ?? [];

    if (artifact?.readError) {
      return {
        id: target.id,
        format: target.format,
        label,
        state: 'error',
        tone: 'error',
        shortLabel: t('cfg.config.target.shortError', { format: label }),
        tooltip: t('cfg.config.target.tooltipError', { format: label }),
        diagnosticCount: diagnostics.length || 1,
      };
    }

    if (artifact?.state === 'current' && diagnostics.length === 0) {
      return {
        id: target.id,
        format: target.format,
        label,
        state: 'ready',
        tone: 'success',
        shortLabel: t('cfg.config.target.shortReady', { format: label }),
        tooltip: t('cfg.config.target.tooltipReady', { format: label }),
        diagnosticCount: 0,
      };
    }

    if (artifact?.state === 'stale' || diagnostics.length > 0) {
      const hasError = artifact?.state === 'missing' && diagnostics.some((item) => item.severity === 'error');
      const health: TargetHealthState = hasError ? 'error' : 'warning';
      const tooltipLines = diagnostics.map((item) => {
        const reason = tk(`diag.${item.code}.reason`, undefined, item.reason ?? '');
        return `${diagnosticLabel(item.code)}${reason ? `：${reason}` : ''}`;
      });
      return {
        id: target.id,
        format: target.format,
        label,
        state: health,
        tone: targetToneForHealth(health),
        shortLabel: t(health === 'error' ? 'cfg.config.target.shortError' : 'cfg.config.target.shortStale', { format: label }),
        tooltip: tooltipLines.length > 0
          ? tooltipLines.join('\n')
          : t('cfg.config.target.tooltipStale', { format: label }),
        diagnosticCount: diagnostics.length,
      };
    }

    return {
      id: target.id,
      format: target.format,
      label,
      state: 'pending',
      tone: 'neutral',
      shortLabel: t('cfg.config.target.shortPending', { format: label }),
      tooltip: t('cfg.config.target.tooltipPending', { format: label }),
      diagnosticCount: 0,
    };
  });

  return {
    id: cfg.id,
    name: cfg.name,
    revision: cfg.revision,
    isRemote: Boolean(tree?.remote),
    hasOrigin: Boolean(tree?.hasOrigin),
    sourceCount,
    nodeCount,
    groupCount,
    routingSummary,
    dnsSummary,
    targets,
    hasIssues: targets.some((item) => item.state === 'warning' || item.state === 'error'),
  };
}

export type CompositionSourceRow = {
  id: string;
  name: string;
  remote: boolean;
  managed: boolean;
  missing: boolean;
  activeNodeCount: number;
};

export type CompositionGroupRow = {
  id: string;
  name: string;
  mode: string;
  memberCount: number;
  invalidCount: number;
};

export type CompositionRuleRow = {
  id: string;
  index: number;
  name: string;
  layer: 'local' | 'subscription';
  isFinal: boolean;
  outboundLabel: string;
  outboundMissing: boolean;
  ruleSetNames: string[];
};

export type CompositionResolverRow = {
  id: string;
  name: string;
  protocol: string;
  address: string;
  isDefault: boolean;
  outboundLabel: string;
  outboundMissing: boolean;
};

export type CompositionPolicyState = 'bound' | 'unbound' | 'missing';

export type CompositionGroup = {
  sources: {
    sourceCount: number;
    nodeCount: number;
    items: CompositionSourceRow[];
    explicitNodes: { id: string; name: string }[];
  };
  groups: {
    groupCount: number;
    items: CompositionGroupRow[];
  };
  routing: {
    policyId?: string;
    policyName?: string;
    state: CompositionPolicyState;
    mode: 'follow' | 'overlay' | 'replace' | 'none';
    modeLabel: string;
    ruleCount: number;
    previewRules: CompositionRuleRow[];
    remainingCount: number;
    finalBinding?: ConfigRefLike | null;
    finalOutboundLabel: string;
    finalOutboundMissing: boolean;
  };
  dns: {
    policyId?: string;
    policyName?: string;
    state: CompositionPolicyState;
    enabled: boolean;
    mode: 'follow' | 'local' | 'none';
    modeLabel: string;
    resolverCount: number;
    matchCount: number;
    defaultResolverLabel: string;
    defaultResolverMissing: boolean;
    resolvers: CompositionResolverRow[];
  };
};

function resolveOutboundDisplay(
  outbound: ConfigRefLike | null | undefined,
  groupNames: Map<string, string>,
  nodeNames: Map<string, string>,
): { label: string; missing: boolean } {
  if (!outbound || !outbound.kind || !outbound.id) {
    return { label: t('cfg.config.binding.unbound'), missing: true };
  }
  if (outbound.kind === 'builtin') {
    if (outbound.id === 'DIRECT') return { label: t('cfg.outbound.direct'), missing: false };
    if (outbound.id === 'REJECT') return { label: t('cfg.outbound.reject'), missing: false };
    return { label: outbound.id, missing: false };
  }
  if (outbound.kind === 'group') {
    const name = groupNames.get(outbound.id);
    return name ? { label: name, missing: false } : { label: t('cfg.owned.missing'), missing: true };
  }
  if (outbound.kind === 'node') {
    const name = nodeNames.get(outbound.id);
    return name ? { label: name, missing: false } : { label: t('cfg.owned.missing'), missing: true };
  }
  return { label: outbound.id, missing: false };
}

function policyState(ref: string | undefined, found: boolean): CompositionPolicyState {
  if (!ref) return 'unbound';
  return found ? 'bound' : 'missing';
}

export function buildCompositionGroup(
  cfg: ConfigLike,
  tree?: ConfigTreeLike | null,
  scopeNodes: { id: string; name: string }[] = [],
  routingPolicy?: RoutingPolicyLike | null,
  dnsPolicy?: DnsPolicyLike | null,
  ruleSetNames: ReadonlyMap<string, string> = new Map(),
): CompositionGroup {
  const sources = tree?.sources ?? [];
  const sourceItems: CompositionSourceRow[] = sources.map((src) => ({
    id: src.id,
    name: src.name,
    remote: src.remote,
    managed: src.managed,
    missing: src.missing,
    activeNodeCount: (src.nodes ?? []).filter((node) => !node.missing).length,
  }));

  const nodeNames = new Map<string, string>();
  for (const src of sources) {
    for (const node of src.nodes ?? []) {
      if (!node.missing) nodeNames.set(node.id, node.name);
    }
  }
  for (const node of scopeNodes) {
    if (!nodeNames.has(node.id)) nodeNames.set(node.id, node.name);
  }

  const explicitNodes = (cfg.scope ?? [])
    .filter((ref) => ref.kind === 'node')
    .map((ref) => ({ id: ref.id, name: nodeNames.get(ref.id) ?? t('cfg.owned.missing') }));

  const activeSourceCount = sourceItems.filter((item) => !item.missing).length;
  const activeNodeCount = sourceItems
    .filter((item) => !item.missing)
    .reduce((sum, item) => sum + item.activeNodeCount, 0) || explicitNodes.length;

  const groups = cfg.groups ?? [];
  const groupNames = new Map(groups.map((item) => [item.id, item.name]));
  const invalidByGroup = new Map<string, number>();
  for (const edge of tree?.members ?? []) {
    if (edge.invalidatedAt) {
      invalidByGroup.set(edge.groupId, (invalidByGroup.get(edge.groupId) ?? 0) + 1);
    }
  }
  const groupItems: CompositionGroupRow[] = groups.map((group) => ({
    id: group.id,
    name: group.name,
    mode: group.mode,
    memberCount: (group.members ?? []).length,
    invalidCount: invalidByGroup.get(group.id) ?? 0,
  }));

  const hasOrigin = Boolean(tree?.hasOrigin);
  const routingState = policyState(cfg.routingPolicyRef, Boolean(routingPolicy));
  const routingMode: CompositionGroup['routing']['mode'] = routingPolicy
    ? (routingPolicy.mode as 'follow' | 'overlay' | 'replace')
    : 'none';
  const routingModeLabel = routingState === 'unbound'
    ? t('cfg.config.routing.unset')
    : routingState === 'missing'
      ? t('cfg.detail.routing.missing')
      : modeLabel(routingPolicy?.mode ?? 'replace', hasOrigin);

  const categoryBindings = cfg.categoryBindings ?? {};
  const effectiveRules = effectiveRoutingRules(routingPolicy);
  const previewLimit = effectiveRules.length <= 5 ? effectiveRules.length : 4;
  const previewRules: CompositionRuleRow[] = effectiveRules.slice(0, previewLimit).map(({ rule, layer }, index) => {
    const outbound = resolveOutboundDisplay(categoryBindings[rule.id], groupNames, nodeNames);
    return {
      id: rule.id,
      index: index + 1,
      name: rule.name,
      layer,
      isFinal: rule.isFinal,
      outboundLabel: outbound.label,
      outboundMissing: outbound.missing,
      ruleSetNames: (rule.ruleSetIds ?? []).map((id) => ruleSetNames.get(id) ?? t('cfg.owned.missing')),
    };
  });
  const finalRule = [...effectiveRules].reverse().find((item) => item.rule.isFinal)?.rule;
  const finalBinding = finalRule ? categoryBindings[finalRule.id] : undefined;
  const finalOutbound = resolveOutboundDisplay(finalBinding, groupNames, nodeNames);

  const dnsState = policyState(cfg.dnsPolicyRef, Boolean(dnsPolicy));
  const effectiveDns = effectiveDnsDefinition(dnsPolicy);
  const dnsDefinition = effectiveDns?.definition;
  const dnsEnabled = Boolean(dnsDefinition?.enabled);
  const dnsMode: CompositionGroup['dns']['mode'] = dnsPolicy
    ? (dnsPolicy.mode as 'follow' | 'local')
    : 'none';
  const dnsModeLabel = dnsState === 'unbound'
    ? t('cfg.config.dns.nativeDefault')
    : dnsState === 'missing'
      ? t('cfg.detail.dns.missing')
      : modeLabel(dnsPolicy?.mode ?? 'local', hasOrigin);

  const resolverBindings = cfg.resolverOutboundBindings ?? {};
  const resolvers: CompositionResolverRow[] = (dnsDefinition?.resolvers ?? []).map((resolver) => {
    const outbound = resolveOutboundDisplay(resolverBindings[resolver.id], groupNames, nodeNames);
    return {
      id: resolver.id,
      name: resolver.name || resolver.address,
      protocol: resolver.protocol,
      address: resolver.address,
      isDefault: resolver.id === dnsDefinition?.defaultResolverId,
      outboundLabel: outbound.label,
      outboundMissing: outbound.missing,
    };
  });
  const defaultResolver = (dnsDefinition?.resolvers ?? []).find((resolver) => resolver.id === dnsDefinition?.defaultResolverId);
  const defaultResolverLabel = defaultResolver
    ? (defaultResolver.name || defaultResolver.address)
    : (dnsDefinition?.defaultResolverId ?? '');

  return {
    sources: {
      sourceCount: activeSourceCount,
      nodeCount: activeNodeCount,
      items: sourceItems,
      explicitNodes,
    },
    groups: {
      groupCount: groupItems.length,
      items: groupItems,
    },
    routing: {
      ...(routingPolicy ? { policyId: routingPolicy.id, policyName: routingPolicy.name } : {}),
      state: routingState,
      mode: routingMode,
      modeLabel: routingModeLabel,
      ruleCount: effectiveRules.length,
      previewRules,
      remainingCount: Math.max(0, effectiveRules.length - previewRules.length),
      finalBinding,
      finalOutboundLabel: finalOutbound.label,
      finalOutboundMissing: finalOutbound.missing,
    },
    dns: {
      ...(dnsPolicy ? { policyId: dnsPolicy.id, policyName: dnsPolicy.name } : {}),
      state: dnsState,
      enabled: dnsEnabled,
      mode: dnsMode,
      modeLabel: dnsModeLabel,
      resolverCount: resolvers.length,
      matchCount: (dnsDefinition?.matches ?? []).length,
      defaultResolverLabel,
      defaultResolverMissing: Boolean(dnsDefinition?.defaultResolverId) && !defaultResolver,
      resolvers,
    },
  };
}

export type DiagnosticView = {
  id: string;
  code: string;
  severity: 'error' | 'warning';
  title: string;
  reason: string;
  impact: string;
  location: string;
  targetId?: string;
  repairIntent?: NavigationIntent;
  repairLabel?: string;
};

export function repairIntentForDiagnostic(
  diag: Pick<DiagnosticLike, 'code' | 'fieldPath' | 'field'>,
  configId: string,
): NavigationIntent | undefined {
  const path = diag.fieldPath ?? diag.field;
  const head = path?.split('/')[0] ?? '';
  const returnTo = { page: 'configurations' as const, objectId: configId };
  if (head === 'subscriptionPort' || diag.code.includes('SUBSCRIPTION_PORT')) {
    return { page: 'settings', returnTo };
  }
  if (head === 'scope' || head === 'entries' || head === 'tasks') {
    return { page: 'sources', configScopeId: configId, returnTo };
  }
  if (head === 'groups' || head === 'members') {
    return { page: 'groups', configScopeId: configId, returnTo };
  }
  if (head === 'classifications' || diag.code.includes('ROUTING') || diag.code.includes('CLASSIFICATION')) {
    return { page: 'routing', configScopeId: configId, returnTo };
  }
  if (head === 'dnsMatches' || diag.code.includes('DNS')) {
    return { page: 'dns', configScopeId: configId, returnTo };
  }
  if (head === 'references' || diag.code.includes('RULESET')) {
    return { page: 'rulesets', configScopeId: configId, returnTo };
  }
  return undefined;
}

export function buildDiagnosticView(
  diag: DiagnosticLike,
  names: Map<string, string>,
  configId: string,
): DiagnosticView {
  const severity = diag.severity === 'error' ? 'error' : 'warning';
  const fieldPath = diag.fieldPath ?? diag.field;
  const subject = diag.subject ?? diag.subjectId ?? '';
  const repairIntent = repairIntentForDiagnostic(diag, configId);
  return {
    id: diag.id || `${diag.code}:${fieldPath ?? ''}:${diag.targetId ?? ''}`,
    code: diag.code,
    severity,
    title: diagnosticLabel(diag.code),
    reason: tk(`diag.${diag.code}.reason`, undefined, diag.reason ?? ''),
    impact: tk(`diag.${diag.code}.impact`, undefined, diag.impact ?? ''),
    location: formatDiagnosticLocation(fieldPath, subject, names),
    targetId: diag.targetId,
    repairIntent,
    repairLabel: repairIntent ? t('cfg.detail.delivery.repairAction') : undefined,
  };
}

export type DeliveryTargetView = {
  id: string;
  format: string;
  formatLabel: string;
  artifactTone: StatusTone;
  artifactText: string;
  artifactDigest?: string;
  artifactStale: boolean;
  lastSuccessText?: string;
  subscriptionState: 'enabled' | 'disabled' | 'unavailable' | 'loading';
  subscriptionEnabled: boolean;
  subscriptionToggleDisabled: boolean;
  subscriptionLabel: string;
  subscriptionUrl?: string;
  canExport: boolean;
  canRotate: boolean;
  diagnostics: DiagnosticView[];
};

export function buildDeliveryTargetView({
  target,
  formatLabel,
  artifact,
  subscription,
  subscriptionUrl,
  configDiagnostics = [],
  names,
  configId,
  busy = false,
}: {
  target: ConfigTargetLike;
  formatLabel: string;
  artifact?: ArtifactLike;
  subscription?: SubscriptionLike;
  subscriptionUrl?: string;
  configDiagnostics?: DiagnosticLike[];
  names: Map<string, string>;
  configId: string;
  busy?: boolean;
}): DeliveryTargetView {
  const status = targetStatus(artifact?.state);
  const artifactTone: StatusTone = artifact?.readError
    ? 'error'
    : status.color === 'success'
      ? 'success'
      : status.color === 'warning'
        ? 'warning'
        : 'neutral';
  const artifactText = artifact?.readError ? t('cfg.target.artifact.readFailed') : status.text;
  const subState: DeliveryTargetView['subscriptionState'] = subscription?.state === 'enabled'
    ? 'enabled'
    : subscription?.state === 'disabled'
      ? 'disabled'
      : subscription?.state === 'unavailable'
        ? 'unavailable'
        : 'loading';

  const subscriptionLabel = subState === 'enabled'
    ? t('cfg.detail.delivery.subOn')
    : subState === 'disabled'
      ? t('cfg.detail.delivery.subOff')
      : subState === 'unavailable'
        ? t('cfg.detail.delivery.subUnavailable')
        : t('cfg.target.subscription.loading');

  const rawDiagnostics: DiagnosticLike[] = [];
  if (subState === 'unavailable' && subscription?.diagnostic) {
    rawDiagnostics.push(subscription.diagnostic);
  }
  for (const item of configDiagnostics) {
    if (item.targetId === target.id) rawDiagnostics.push(item);
  }
  for (const item of artifact?.diagnostics ?? []) rawDiagnostics.push(item);

  const seenDiag = new Set<string>();
  const diagnostics: DiagnosticView[] = [];
  for (const item of rawDiagnostics) {
    const view = buildDiagnosticView(item, names, configId);
    const dedupKey = `${view.code}:${view.location}`;
    if (!seenDiag.has(dedupKey)) {
      seenDiag.add(dedupKey);
      diagnostics.push(view);
    }
  }

  const lastSuccessText = artifact?.state === 'stale' && artifact.lastSuccess
    ? t('cfg.target.artifact.lastSuccess', { time: new Date(artifact.lastSuccess).toLocaleString() })
    : undefined;

  return {
    id: target.id,
    format: target.format,
    formatLabel,
    artifactTone,
    artifactText,
    artifactDigest: artifact?.digest,
    artifactStale: artifact?.state === 'stale',
    lastSuccessText,
    subscriptionState: subState,
    subscriptionEnabled: subState === 'enabled',
    subscriptionToggleDisabled: busy || subState === 'loading' || subState === 'unavailable',
    subscriptionLabel,
    subscriptionUrl: subState === 'enabled' ? subscriptionUrl : undefined,
    canExport: Boolean(artifact?.digest) && !busy,
    canRotate: subState !== 'loading' && !busy,
    diagnostics,
  };
}
