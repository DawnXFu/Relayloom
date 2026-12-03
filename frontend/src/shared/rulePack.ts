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
    { value: 'cn', label: t('pack.region.cn.label') },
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

export function packImportRequest(configId: string, source: PackSource, selectedSetKeys: string[], duplicateMode?: DuplicateMode): RulePackCommitRequest {
  return source.builtin ? { configId, builtinPackId: source.pack.pack.id, duplicateMode } : { configId, pack: source.pack, selectedSetKeys, duplicateMode };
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
