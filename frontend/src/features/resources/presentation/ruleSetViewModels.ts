import { atomToRuleLine } from '../../../shared/editorJson.ts';
import { geoRuleLabel } from '../../../shared/geo.ts';
import { t } from '../../../shared/i18nCore.ts';
import { packSetSummary } from '../../../shared/rulePack.ts';
import { ruleSourceKind } from '../ruleLabels.ts';

export type RuleSetLike = {
  id: string;
  name: string;
  category?: string;
  sourceKind: string;
  revision?: string;
  atoms?: { kind: string; value: string }[] | null;
  remote?: { url: string; format: string; matchKind: string } | null;
  remoteVariants?: {
    mihomo?: { url: string; format: string; matchKind: string } | null;
    singbox?: { url: string; format: string; matchKind: string } | null;
  } | null;
  geo?: { kind: string; code: string; singboxUrl?: string } | null;
};

export type RuleSetUsageRouting = {
  id: string;
  name: string;
  ruleNames: string[];
};

export type RuleSetUsageDns = {
  id: string;
  name: string;
  matchCount: number;
};

export type RuleSetUsageConfiguration = {
  id: string;
  name: string;
};

/** Workspace-level reference roll-up for one rule set. */
export type RuleSetUsage = {
  routing: RuleSetUsageRouting[];
  dns: RuleSetUsageDns[];
  configurations: RuleSetUsageConfiguration[];
};

export type RuleSetPolicyLike = {
  id: string;
  name: string;
  localRules?: { name: string; ruleSetIds?: string[] | null }[] | null;
  subscriptionRules?: { name: string; ruleSetIds?: string[] | null }[] | null;
};

export type RuleSetDnsPolicyLike = {
  id: string;
  name: string;
  localDns?: { matches?: { ruleSetIds?: string[] | null; ruleSetId?: string }[] | null } | null;
  subscriptionDns?: { matches?: { ruleSetIds?: string[] | null; ruleSetId?: string }[] | null } | null;
};

export type RuleSetConfigLike = {
  id: string;
  name: string;
  routingPolicyRef?: string;
  dnsPolicyRef?: string;
};

export type RuleSetCatalogItem<T extends RuleSetLike = RuleSetLike> = {
  ruleSet: T;
  id: string;
  name: string;
  category: string;
  sourceKind: string;
  sourceKindLabel: string;
  summary: string;
  usedByRoutingNames: string[];
  usedByDnsCount: number;
  referencedByPolicyNames: string[];
  referencedByConfigNames: string[];
  referenceCount: number;
  previewLines: string[];
  totalAtoms: number;
};

function emptyUsage(): RuleSetUsage {
  return { routing: [], dns: [], configurations: [] };
}

function usageFor(map: Map<string, RuleSetUsage>, id: string): RuleSetUsage {
  let usage = map.get(id);
  if (!usage) {
    usage = emptyUsage();
    map.set(id, usage);
  }
  return usage;
}

/**
 * Derive "referenced by" purely from the workspace policies and configurations
 * that reference them. No backend endpoint beyond List* is invented.
 */
export function collectRuleSetUsage(
  ruleSets: readonly Pick<RuleSetLike, 'id'>[],
  routingPolicies: readonly RuleSetPolicyLike[],
  dnsPolicies: readonly RuleSetDnsPolicyLike[],
  configurations: readonly RuleSetConfigLike[],
): Map<string, RuleSetUsage> {
  const usageById = new Map<string, RuleSetUsage>();
  for (const ruleSet of ruleSets) usageById.set(ruleSet.id, emptyUsage());

  for (const policy of routingPolicies) {
    const bySet = new Map<string, string[]>();
    for (const rule of [...(policy.localRules ?? []), ...(policy.subscriptionRules ?? [])]) {
      for (const setId of rule.ruleSetIds ?? []) {
        const names = bySet.get(setId) ?? [];
        if (!names.includes(rule.name)) names.push(rule.name);
        bySet.set(setId, names);
      }
    }
    for (const [setId, ruleNames] of bySet) {
      usageFor(usageById, setId).routing.push({ id: policy.id, name: policy.name, ruleNames });
    }
  }

  for (const policy of dnsPolicies) {
    const counts = new Map<string, number>();
    for (const definition of [policy.localDns, policy.subscriptionDns]) {
      for (const match of definition?.matches ?? []) {
        const ids = Array.isArray(match.ruleSetIds) ? match.ruleSetIds : (match.ruleSetId ? [match.ruleSetId] : []);
        for (const setId of ids) {
          counts.set(setId, (counts.get(setId) ?? 0) + 1);
        }
      }
    }
    for (const [setId, matchCount] of counts) {
      usageFor(usageById, setId).dns.push({ id: policy.id, name: policy.name, matchCount });
    }
  }

  for (const usage of usageById.values()) {
    const routingIds = new Set(usage.routing.map((item) => item.id));
    const dnsIds = new Set(usage.dns.map((item) => item.id));
    usage.configurations = configurations
      .filter((cfg) => (
        (cfg.routingPolicyRef != null && routingIds.has(cfg.routingPolicyRef))
        || (cfg.dnsPolicyRef != null && dnsIds.has(cfg.dnsPolicyRef))
      ))
      .map((cfg) => ({ id: cfg.id, name: cfg.name }));
  }

  return usageById;
}

function buildPreviewLines(rs: RuleSetLike): { previewLines: string[]; totalAtoms: number } {
  if (rs.sourceKind === 'geo' && rs.geo) {
    const lines = [geoRuleLabel(rs.geo.kind, rs.geo.code)];
    if (rs.geo.singboxUrl) lines.push(`sing-box: ${rs.geo.singboxUrl}`);
    return { previewLines: lines, totalAtoms: 0 };
  }
  if (rs.sourceKind === 'remote') {
    const lines: string[] = [];
    if (rs.remote?.url) {
      lines.push(`${rs.remote.format} · ${rs.remote.matchKind}: ${rs.remote.url}`);
    }
    if (rs.remoteVariants?.mihomo?.url) {
      lines.push(`Mihomo (${rs.remoteVariants.mihomo.format}): ${rs.remoteVariants.mihomo.url}`);
    }
    if (rs.remoteVariants?.singbox?.url) {
      lines.push(`sing-box (${rs.remoteVariants.singbox.format}): ${rs.remoteVariants.singbox.url}`);
    }
    return { previewLines: lines, totalAtoms: 0 };
  }
  const atoms = rs.atoms ?? [];
  return {
    previewLines: atoms.slice(0, 40).map(atomToRuleLine),
    totalAtoms: atoms.length,
  };
}

export function buildRuleSetCatalogItem<T extends RuleSetLike>(
  ruleSet: T,
  usage: RuleSetUsage = emptyUsage(),
): RuleSetCatalogItem<T> {
  const usedByRoutingNames: string[] = [];
  for (const policy of usage.routing) {
    for (const name of policy.ruleNames) {
      if (!usedByRoutingNames.includes(name)) usedByRoutingNames.push(name);
    }
  }
  const usedByDnsCount = usage.dns.reduce((sum, item) => sum + item.matchCount, 0);
  const referencedByPolicyNames = [
    ...usage.routing.map((item) => item.name),
    ...usage.dns.map((item) => item.name),
  ];
  const referencedByConfigNames = usage.configurations.map((item) => item.name);
  const referenceCount = usedByRoutingNames.length + usedByDnsCount;
  const { previewLines, totalAtoms } = buildPreviewLines(ruleSet);

  return {
    ruleSet,
    id: ruleSet.id,
    name: ruleSet.name,
    category: (ruleSet.category ?? '').trim(),
    sourceKind: ruleSet.sourceKind,
    sourceKindLabel: ruleSourceKind(ruleSet.sourceKind),
    summary: packSetSummary(ruleSet),
    usedByRoutingNames,
    usedByDnsCount,
    referencedByPolicyNames,
    referencedByConfigNames,
    referenceCount,
    previewLines,
    totalAtoms,
  };
}

export function formatRuleSetUsageMeta(item: Pick<RuleSetCatalogItem, 'usedByRoutingNames' | 'usedByDnsCount' | 'referenceCount'>): string[] {
  const meta: string[] = [];
  if (item.usedByRoutingNames.length > 0) {
    meta.push(t('rs.usage.routing', { name: item.usedByRoutingNames.join(t('common.listSeparator')) }));
  }
  if (item.usedByDnsCount > 0) {
    meta.push(t('rs.usage.dns', { count: item.usedByDnsCount }));
  }
  if (item.referenceCount === 0) {
    meta.push(t('rs.usage.unused'));
  }
  return meta;
}

export const UNCATEGORIZED_FILTER = '__uncategorized__';

export type RuleSetCategoryGroup<T extends RuleSetCatalogItem = RuleSetCatalogItem> = {
  key: string;
  category: string;
  label: string;
  items: T[];
};

export function collectRuleSetCategories(
  items: readonly Pick<RuleSetCatalogItem, 'category'>[],
  extraCategories: readonly string[] = [],
): string[] {
  const unique = new Set<string>();
  for (const item of items) {
    const trimmed = item.category.trim();
    if (trimmed) unique.add(trimmed);
  }
  for (const raw of extraCategories) {
    const trimmed = raw.trim();
    if (trimmed) unique.add(trimmed);
  }
  return [...unique].sort((a, b) => a.localeCompare(b));
}

export function groupRuleSetCatalogItems<T extends RuleSetCatalogItem>(
  items: readonly T[],
): RuleSetCategoryGroup<T>[] {
  const buckets = new Map<string, T[]>();
  const uncategorized: T[] = [];
  for (const item of items) {
    const category = item.category.trim();
    if (!category) {
      uncategorized.push(item);
      continue;
    }
    const list = buckets.get(category) ?? [];
    list.push(item);
    buckets.set(category, list);
  }
  const groups: RuleSetCategoryGroup<T>[] = [...buckets.keys()]
    .sort((a, b) => a.localeCompare(b))
    .map((category) => ({
      key: category,
      category,
      label: category,
      items: buckets.get(category) ?? [],
    }));
  if (uncategorized.length > 0) {
    groups.push({
      key: UNCATEGORIZED_FILTER,
      category: '',
      label: t('rs.category.uncategorized'),
      items: uncategorized,
    });
  }
  return groups;
}

export function filterRuleSetCatalogItems<T extends RuleSetCatalogItem>(
  items: readonly T[],
  query: string,
  sourceKindFilter = 'all',
  categoryFilter = 'all',
): T[] {
  const q = query.trim().toLocaleLowerCase();
  return items.filter((item) => {
    if (sourceKindFilter !== 'all' && item.sourceKind !== sourceKindFilter) return false;
    if (categoryFilter === UNCATEGORIZED_FILTER && item.category !== '') return false;
    if (categoryFilter !== 'all' && categoryFilter !== UNCATEGORIZED_FILTER && item.category !== categoryFilter) {
      return false;
    }
    if (!q) return true;
    return (
      item.name.toLocaleLowerCase().includes(q)
      || item.category.toLocaleLowerCase().includes(q)
      || item.summary.toLocaleLowerCase().includes(q)
      || item.sourceKindLabel.toLocaleLowerCase().includes(q)
      || item.referencedByPolicyNames.some((name) => name.toLocaleLowerCase().includes(q))
      || item.referencedByConfigNames.some((name) => name.toLocaleLowerCase().includes(q))
    );
  });
}
