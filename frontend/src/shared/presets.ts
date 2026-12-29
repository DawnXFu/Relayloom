import { getLocale, lookup, t, type MessageKey } from './i18nCore.ts';
import type { Ref, RoutingRule, RuleSet } from '../bindings/relayloom/internal/domain/resources/models';
import { DIRECT_REF } from './refs.ts';

export interface RoutingTemplate {
  id: string;
  group: 'global' | 'cn';
  name: string;
  description: string;
  classifications: { name: string; ruleSetKeys: string[]; isFinal: boolean }[];
}

function classification(name: MessageKey, ...ruleSetKeys: string[]) {
  return { name: t(name), ruleSetKeys, isFinal: false };
}

function gameClassifications() {
  return [
    classification('preset.class.gameDownload', 'category-game-platforms-download'),
    classification('preset.class.games', 'category-games'),
  ];
}

export function routingTemplates(): RoutingTemplate[] {
  const final = { name: t('preset.class.final'), ruleSetKeys: [], isFinal: true };
  return [
    {
      id: 'global_proxy', group: 'global',
      name: t('preset.routing.global.name'), description: t('preset.routing.global.description'),
      classifications: [classification('preset.class.lan', 'lan'), final],
    },
    {
      id: 'standard_split', group: 'cn',
      name: t('preset.routing.cn.name'), description: t('preset.routing.cn.description'),
      classifications: [
        classification('preset.class.lan', 'lan'),
        classification('preset.class.ads', 'category-ads-all'),
        classification('preset.class.ai', 'category-ai-!cn'),
        classification('preset.class.telegram', 'telegram'),
        classification('preset.class.twitter', 'twitter'),
        classification('preset.class.media', 'youtube', 'netflix', 'disney', 'spotify'),
        classification('preset.class.dev', 'category-dev'),
        classification('preset.class.google', 'google'),
        classification('preset.class.apple', 'apple'),
        ...gameClassifications(),
        classification('preset.class.microsoft', 'microsoft'),
        classification('preset.class.scholar', 'category-scholar-!cn'),
        classification('preset.class.cn', 'cn', 'geoip:cn'),
        classification('preset.class.overseas', 'geolocation-!cn'),
        final,
      ],
    },
  ];
}

export interface RuleSetLike {
  id: string;
  name: string;
  /** Immutable catalog key persisted for builtin pack sets. */
  builtinKey?: string | null;
}

/**
 * Resolves template catalog keys to workspace rule-set IDs. The immutable
 * BuiltinKey wins so renamed sets and locale switches keep matching; rows
 * without a key (historical imports) fall back to the localized set name.
 */
export function templateRuleSetIds(keys: string[], sets: RuleSetLike[]): string[] {
  const active = getLocale();
  const other = active === 'zh-CN' ? 'en-US' : 'zh-CN';
  return keys.flatMap((key) => {
    const label = `pack.set.${key}.name`;
    const set =
      sets.find((item) => item.builtinKey === key) ??
      sets.find(({ name }) => name === lookup(label, active)) ??
      sets.find(({ name }) => name === lookup(label, other));
    return set ? [set.id] : [];
  });
}

// Only bind the imported catalog entries. A user-authored set with the same
// label can contain unrelated domains and must not be routed directly.
export function gamePresetRules(
  sets: RuleSet[], rules: RoutingRule[], proxy: Ref | undefined, newId: () => string,
) {
  const [downloads, platforms] = gameClassifications();
  const uses = (id: string) => rules.find((rule) => !rule.isFinal && rule.ruleSetIds?.includes(id));
  function imported(key: string) {
    const matches = sets.filter((set) => set.builtinKey === key);
    return matches.find((set) => uses(set.id)) ?? matches[0];
  }
  const download = imported(downloads.ruleSetKeys[0]);
  const platform = imported(platforms.ruleSetKeys[0]);
  if (!download || !platform) return { issue: 'pol.routing.gameMissing' } as const;

  const downloadRule = uses(download.id);
  const platformRule = uses(platform.id);
  if (!platformRule && !proxy) return { issue: 'pol.routing.gameProxy' } as const;

  const next = [...rules];
  if (downloadRule && platformRule) {
    const from = next.indexOf(downloadRule);
    const to = next.indexOf(platformRule);
    // Moving a mixed classification would also reprioritize unrelated sets.
    if (from <= to || downloadRule.ruleSetIds?.length !== 1) {
      return { issue: 'pol.routing.gameExists' } as const;
    }
    next.splice(from, 1);
    next.splice(to, 0, downloadRule);
    return { rules: next } as const;
  }
  if (!downloadRule) {
    const ids = [download.id];
    // The first preview stored the offline chunk host in a separate set.
    const legacy = imported('game-download-extra');
    if (legacy && !uses(legacy.id) && download.sourceKind === 'manual' &&
        !download.atoms?.some((atom) => atom.value === 'egs-cloudfront-chunks.epicgamescdn.com')) {
      ids.push(legacy.id);
    }
    next.unshift({ name: downloads.name, isFinal: false, id: newId(), ruleSetIds: ids, outbound: { ...DIRECT_REF } });
  }
  if (!platformRule && proxy) {
    const index = downloadRule ? next.indexOf(downloadRule) + 1 : 1;
    next.splice(index, 0, { name: platforms.name, isFinal: false, id: newId(), ruleSetIds: [platform.id], outbound: { ...proxy } });
  }
  return { rules: next } as const;
}

export function routingTemplateGroups() {
  const templates = routingTemplates();
  return [
    { label: t('preset.group.global'), options: templates.filter((item) => item.group === 'global').map((item) => ({ value: item.id, label: item.name })) },
    { label: t('preset.group.cn'), options: templates.filter((item) => item.group === 'cn').map((item) => ({ value: item.id, label: item.name })) },
  ];
}
