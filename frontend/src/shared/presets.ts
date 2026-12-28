import { getLocale, lookup, t, type MessageKey } from './i18nCore.ts';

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
        classification('preset.class.microsoft', 'microsoft'),
        classification('preset.class.gameDownload', 'category-game-platforms-download', 'game-download-extra'),
        classification('preset.class.games', 'category-games'),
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

export function routingTemplateGroups() {
  const templates = routingTemplates();
  return [
    { label: t('preset.group.global'), options: templates.filter((item) => item.group === 'global').map((item) => ({ value: item.id, label: item.name })) },
    { label: t('preset.group.cn'), options: templates.filter((item) => item.group === 'cn').map((item) => ({ value: item.id, label: item.name })) },
  ];
}
