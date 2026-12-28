import type { RulePackCommitRequest, RulePackCommitResult } from '../bindings/relayloom/internal/desktop/models';
import type { RulePack, RulePackSet, RuleSet } from '../bindings/relayloom/internal/domain/resources/models';
import { atomToRuleLine } from './editorJson.ts';
import { geoRuleLabel } from './geo.ts';
import { t, tk } from './i18nCore.ts';

export type DuplicateMode = 'skip' | 'copy';
export type PackSource = { pack: RulePack; builtin: boolean };

export function packRegions() {
  return [
    { value: 'global', label: t('pack.region.global.label') },
    { value: 'cn', label: 'cn' },
    { value: '!cn', label: '!cn' },
    { value: 'us', label: 'us' },
    { value: 'eu', label: 'eu' },
    { value: 'jp', label: 'jp' },
    { value: 'custom', label: t('pack.region.custom.label') },
  ];
}

export function packName({ pack: { pack }, builtin }: PackSource): string {
  return builtin ? tk(`pack.${pack.id}.name`, undefined, pack.name) : pack.name;
}

export function packDescription({ pack: { pack }, builtin }: PackSource): string {
  return builtin ? tk(`pack.${pack.id}.description`, undefined, pack.description) : pack.description;
}

export function packSetName(item: RulePackSet, builtin: boolean): string {
  return builtin ? tk(`pack.set.${item.key}.name`, undefined, item.name) : item.name;
}

const BUILTIN_SET_GROUPS: [string, () => string, string[]][] = [
  ['local', () => t('res.pack.group.local'), ['lan', 'cn', 'geoip:cn', 'geolocation-!cn']],
  ['ai', () => t('res.pack.group.ai'), ['category-ai-!cn', 'category-ai-cn']],
  ['social', () => t('res.pack.group.social'), ['telegram', 'twitter']],
  ['streaming', () => t('res.pack.group.streaming'), ['youtube', 'netflix', 'disney', 'spotify']],
  ['dev', () => t('res.pack.group.dev'), ['category-dev', 'category-scholar-!cn']],
  ['platform', () => t('res.pack.group.platform'), ['google', 'apple', 'microsoft']],
  ['games', () => t('res.pack.group.games'), ['category-game-platforms-download', 'game-download-extra', 'category-games']],
  ['ads', () => t('res.pack.group.ads'), ['category-ads-all']],
];

/**
 * Groups built-in sets by theme and external .rlp sets by their declared
 * category (with uncategorized sets trailing when mixed).
 */
export function groupPackSets(sets: RulePackSet[], builtin: boolean): { id: string; label: string; sets: RulePackSet[] }[] {
  if (!builtin) {
    const hasCategories = sets.some((set) => Boolean(set.category?.trim()));
    if (!hasCategories) return [{ id: 'all', label: '', sets }];
    const buckets = new Map<string, RulePackSet[]>();
    const uncategorized: RulePackSet[] = [];
    for (const set of sets) {
      const cat = set.category?.trim() ?? '';
      if (!cat) {
        uncategorized.push(set);
        continue;
      }
      const list = buckets.get(cat) ?? [];
      list.push(set);
      buckets.set(cat, list);
    }
    const groups = [...buckets.keys()]
      .sort((a, b) => a.localeCompare(b))
      .map((cat) => ({ id: `cat:${cat}`, label: cat, sets: buckets.get(cat) ?? [] }));
    if (uncategorized.length > 0) {
      groups.push({ id: 'cat:uncategorized', label: t('rs.category.uncategorized'), sets: uncategorized });
    }
    return groups;
  }
  const placed = new Set<string>();
  const groups = BUILTIN_SET_GROUPS.map(([id, label, keys]) => {
    const members = keys.flatMap((key) => sets.filter((set) => set.key === key));
    members.forEach((set) => placed.add(set.key));
    return { id, label: label(), sets: members };
  }).filter((group) => group.sets.length > 0);
  const rest = sets.filter((set) => !placed.has(set.key));
  return rest.length > 0 ? [...groups, { id: 'other', label: '', sets: rest }] : groups;
}

export function packSetSummary(set: Pick<RuleSet, 'atoms' | 'geo' | 'remote' | 'remoteVariants'>): string {
  if (set.geo) return geoRuleLabel(set.geo.kind, set.geo.code);
  if (set.remoteVariants) {
    const formats = [set.remoteVariants.mihomo?.format, set.remoteVariants.singbox?.format, set.remote?.format].filter(Boolean);
    return t('pack.set.remoteVariants', { formats: formats.join(t('pack.targetSeparator')) });
  }
  if (set.remote) return t('pack.set.remoteFormat', { format: set.remote.format });
  const count = set.atoms?.length ?? 0;
  return t(count === 1 ? 'pack.set.atoms.one' : 'pack.set.atoms.many', { count });
}

export function packSetSample(set: RulePackSet): string {
  return (set.atoms ?? []).slice(0, 3).map(atomToRuleLine).join(t('common.listSeparator'));
}

export function packImportRequest(source: PackSource, selectedSetKeys: string[], duplicateMode?: DuplicateMode): RulePackCommitRequest {
  return source.builtin ? { builtinPackId: source.pack.pack.id, duplicateMode } : { pack: source.pack, selectedSetKeys, duplicateMode };
}

export function packImportOutcome(result: RulePackCommitResult) {
  const duplicateNames = result.duplicateNames ?? [];
  if (duplicateNames.length > 0) return { kind: 'duplicates' as const, names: duplicateNames };
  const count = result.setIds?.length ?? 0;
  return count > 0 ? { kind: 'imported' as const, count } : { kind: 'skipped' as const };
}

export function dnsRuleSetApplicable(set: RuleSet): boolean {
  switch (set.sourceKind) {
    case 'manual':
    case 'file': return !(set.atoms ?? []).some((atom) => atom.kind === 'cidr');
    case 'geo': return set.geo?.kind === 'geosite';
    case 'remote': {
      const variants = [set.remote, set.remoteVariants?.mihomo, set.remoteVariants?.singbox].filter((rule) => rule != null);
      return variants.length > 0 && variants.every((rule) => rule.matchKind === 'domain');
    }
    default: return false;
  }
}
