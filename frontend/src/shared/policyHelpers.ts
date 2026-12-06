import { t } from './i18nCore.ts';

export type EffectiveRule<T> = { rule: T; layer: 'local' | 'subscription' };

/** Mirrors the backend projection for the effective routing layer. */
export function effectiveRoutingRules<T>(policy?: {
  mode: string;
  localRules?: readonly T[] | null;
  subscriptionRules?: readonly T[] | null;
} | null): EffectiveRule<T>[] {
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

export function bindingStateLabel(state: string): string {
  switch (state) {
    case 'ok':
      return t('pol.usage.bindingOk');
    case 'missing_binding':
      return t('pol.usage.missingBinding');
    case 'missing_policy':
      return t('pol.usage.missingPolicy');
    case 'incompatible':
      return t('pol.usage.incompatible');
    default:
      return state;
  }
}

export type PolicyUsageLike = {
  configName: string;
  targetSummary?: readonly string[] | null;
  bindingState: string;
};

export type PolicyDeleteImpactGroup = { label: string; items: string[] };

type ConfigurationTargetLike = { id: string; format: string };
type ConfigurationLike = {
  name: string;
  targets?: readonly ConfigurationTargetLike[] | null;
};

function targetLabel(targetId: string, configurations: readonly ConfigurationLike[]): string {
  for (const config of configurations) {
    for (const target of config.targets ?? []) {
      if (target.id === targetId) return `${config.name} · ${target.format}`;
    }
  }
  return targetId;
}

/** Formats policy deletion impacts without depending on a feature page. */
export function policyDeleteImpacts({
  usage,
  targetIds,
  configurations,
}: {
  usage?: readonly PolicyUsageLike[] | null;
  targetIds?: readonly string[] | null;
  configurations: readonly ConfigurationLike[];
}): PolicyDeleteImpactGroup[] {
  const impacts: PolicyDeleteImpactGroup[] = [];
  const rows = usage ?? [];
  if (rows.length > 0) {
    impacts.push({
      label: t('pol.page.affectedRefs'),
      items: rows.map((item) => {
        const targets = (item.targetSummary ?? []).filter(Boolean).join(t('common.listSeparator'));
        const state = bindingStateLabel(item.bindingState);
        return targets ? `${item.configName} · ${state} · ${targets}` : `${item.configName} · ${state}`;
      }),
    });
  }
  const ids = targetIds ?? [];
  if (ids.length > 0) {
    impacts.push({
      label: t('pol.page.affectedTargets'),
      items: ids.map((id) => targetLabel(id, configurations)),
    });
  }
  return impacts;
}
