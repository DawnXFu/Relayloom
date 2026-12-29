import { deepEqual, equal, ok } from 'node:assert/strict';
import { test } from 'node:test';
import { setLocale } from '../src/shared/i18nCore.ts';
import {
  defaultGeoSettings, geoKindOptions, geoRuleLabel, geoSettingsIssue, geoURLIssue, validGeoCode,
} from '../src/shared/geo.ts';
import { dnsRuleSetApplicable, groupPackSets, packImportOutcome, packImportRequest, packName, packSetName, packSetSample, packSetSummary } from '../src/shared/rulePack.ts';
import { gamePresetRules, routingTemplates, templateRuleSetIds } from '../src/shared/presets.ts';

test('geo settings defaults point at public databases and stay valid', () => {
  equal(defaultGeoSettings.mihomoGeoAutoUpdate, true);
  equal(defaultGeoSettings.mihomoGeoUpdateInterval, 24);
  ok(defaultGeoSettings.mihomoGeoIpUrl.endsWith('/geoip.dat'));
  ok(defaultGeoSettings.mihomoGeoSiteUrl.endsWith('/geosite.dat'));
  ok(defaultGeoSettings.mihomoMmdbUrl.endsWith('/country.mmdb'));
  ok(defaultGeoSettings.mihomoAsnUrl.endsWith('/GeoLite2-ASN.mmdb'));
  ok(defaultGeoSettings.singboxGeoSiteTemplate.includes('{name}'));
  ok(defaultGeoSettings.singboxGeoIpTemplate.includes('{name}'));
  equal(geoSettingsIssue(defaultGeoSettings), '');
});

test('geo codes accept tag characters and reject everything else', () => {
  for (const code of ['cn', 'private', 'category-ads-all', 'geolocation-!cn', 'us_west.1']) {
    equal(validGeoCode(code), true, code);
  }
  for (const code of ['', ' ', 'cn ', 'cn/../x', 'a'.repeat(129), '分类']) {
    equal(validGeoCode(code), false, code);
  }
});

test('geo urls allow empty, require http(s) hosts, and keep templates usable', () => {
  setLocale('zh-CN');
  equal(geoURLIssue(''), '');
  equal(geoURLIssue('https://example.com/geoip.dat'), '');
  equal(geoURLIssue('https://example.com/{name}.srs', true), '');
  equal(geoURLIssue('https://example.com/a.dat#frag'), '地址不能包含空白字符或 #。');
  equal(geoURLIssue('ftp://example.com/a.dat'), '请填写完整的 http(s) 地址。');
  equal(geoURLIssue('not a url'), '请填写完整的 http(s) 地址。');
  equal(geoURLIssue(`https://example.com/${'a'.repeat(2048)}`), '地址长度不能超过 2048 个字符。');

  setLocale('en-US');
  equal(geoURLIssue('https://example.com/a.dat#frag'), 'The address cannot contain whitespace or #.');
  equal(geoURLIssue('ftp://example.com/a.dat'), 'Enter a complete http(s) address.');
  equal(geoURLIssue(`https://example.com/${'a'.repeat(2048)}`), 'The address cannot exceed 2048 characters.');
  setLocale('zh-CN');
});

test('geo settings validate the interval and require {name} only in templates', () => {
  setLocale('zh-CN');
  equal(geoSettingsIssue({ ...defaultGeoSettings, mihomoGeoUpdateInterval: 0 }).includes('1 到 720'), true);
  equal(geoSettingsIssue({ ...defaultGeoSettings, mihomoGeoUpdateInterval: 721 }).includes('1 到 720'), true);
  equal(geoSettingsIssue({ ...defaultGeoSettings, mihomoGeoUpdateInterval: 720 }), '');
  const noTemplate = { ...defaultGeoSettings, singboxGeoSiteTemplate: 'https://example.com/geosite.srs' };
  equal(geoSettingsIssue(noTemplate).includes('{name}'), true);

  setLocale('en-US');
  equal(
    geoSettingsIssue({ ...defaultGeoSettings, mihomoGeoUpdateInterval: 0 }),
    'The Geo database update interval must be between 1 and 720 hours.',
  );
  equal(geoSettingsIssue(noTemplate), 'The template must include the {name} placeholder.');

  setLocale('zh-CN');
  const cleared = {
    ...defaultGeoSettings,
    mihomoGeoIpUrl: '', mihomoGeoSiteUrl: '', mihomoMmdbUrl: '', mihomoAsnUrl: '',
    singboxGeoSiteTemplate: '', singboxGeoIpTemplate: '',
  };
  equal(geoSettingsIssue(cleared), '');
});

test('geo labels read naturally in rule lists', () => {
  setLocale('zh-CN');
  equal(geoRuleLabel('geosite', 'cn'), 'GeoSite · cn');
  equal(geoRuleLabel('geoip', 'private'), 'GeoIP · private');
  equal(geoRuleLabel(), 'Geo 规则');

  setLocale('en-US');
  equal(geoRuleLabel('geosite', 'cn'), 'GeoSite · cn');
  equal(geoRuleLabel('geoip', 'private'), 'GeoIP · private');
  equal(geoRuleLabel(), 'Geo rule');
  setLocale('zh-CN');
});

test('geo kind options are built on demand and follow the locale', () => {
  setLocale('zh-CN');
  equal(geoKindOptions().map((item) => item.value).join(','), 'geosite,geoip');
  equal(geoKindOptions()[0].label, 'GeoSite（域名分类）');
  equal(geoKindOptions()[1].label, 'GeoIP（地址分类）');

  setLocale('en-US');
  equal(geoKindOptions()[0].label, 'GeoSite (domain categories)');
  equal(geoKindOptions()[1].label, 'GeoIP (IP categories)');
  setLocale('zh-CN');
});

const pack = {
  schemaVersion: 1,
  pack: { id: 'builtin-offline', region: 'cn', name: 'External', description: 'Example' },
  ruleSets: [
    { key: 'cn', name: 'Custom China domains', geo: { kind: 'geosite', code: 'cn' } },
    { key: 'lan', name: 'Custom LAN', atoms: [{ kind: 'cidr', value: '10.0.0.0/8' }] },
  ],
};

test('only built-ins use localized names and always send the whole pack ID', () => {
  setLocale('zh-CN');
  equal(packSetName(pack.ruleSets[0], true), 'CN 域名');
  equal(packSetName(pack.ruleSets[0], false), 'Custom China domains');
  equal(packName({ pack, builtin: false }), 'External');
  setLocale('en-US');
  equal(packSetName(pack.ruleSets[0], true), 'CN Domains');
  equal(packName({ pack, builtin: true }), 'Standard Rule Pack · Local Offline Edition');
  deepEqual(packImportRequest({ pack, builtin: true }, ['lan'], 'copy'), { builtinPackId: 'builtin-offline', duplicateMode: 'copy' });
  deepEqual(packImportRequest({ pack, builtin: false }, ['lan'], 'skip'), { pack, selectedSetKeys: ['lan'], duplicateMode: 'skip' });
  setLocale('zh-CN');
});

test('duplicate outcomes prompt before writes and an all-skipped result is successful', () => {
  deepEqual(packImportOutcome({ setIds: [], duplicateNames: ['中国大陆域名'] }), { kind: 'duplicates', names: ['中国大陆域名'] });
  deepEqual(packImportOutcome({ setIds: [], duplicateNames: [] }), { kind: 'skipped' });
  deepEqual(packImportOutcome({ setIds: ['new-set'], duplicateNames: [] }), { kind: 'imported', count: 1 });
});

test('rule pack details describe Geo, remote variants and inline atom samples', () => {
  setLocale('en-US');
  equal(packSetSummary(pack.ruleSets[0]), 'GeoSite · cn');
  equal(packSetSummary(pack.ruleSets[1]), '1 rule');
  equal(packSetSample(pack.ruleSets[1]), 'IP-CIDR,10.0.0.0/8');
  equal(packSetSummary({ remoteVariants: { mihomo: { format: 'mihomo_mrs' }, singbox: { format: 'singbox_binary' } } }), 'Remote rules · mihomo_mrs / singbox_binary');
  setLocale('zh-CN');
});

test('DNS options exclude CIDRs, GeoIP and remote sets with any non-domain payload', () => {
  equal(dnsRuleSetApplicable({ sourceKind: 'manual', atoms: [{ kind: 'suffix' }] }), true);
  equal(dnsRuleSetApplicable({ sourceKind: 'file', atoms: pack.ruleSets[1].atoms }), false);
  equal(dnsRuleSetApplicable({ sourceKind: 'geo', geo: pack.ruleSets[0].geo }), true);
  equal(dnsRuleSetApplicable({ sourceKind: 'geo', geo: { kind: 'geoip' } }), false);
  equal(dnsRuleSetApplicable({ sourceKind: 'remote', remote: { matchKind: 'domain' } }), true);
  equal(dnsRuleSetApplicable({ sourceKind: 'remote', remoteVariants: { mihomo: { matchKind: 'domain' }, singbox: { matchKind: 'ip' } } }), false);
});

test('groupPackSets groups external .rlp packs by declared category with uncategorized trailing', () => {
  setLocale('en-US');
  const categorized = groupPackSets([
    { key: 'a', name: 'OpenAI', category: 'AI' },
    { key: 'b', name: 'YouTube', category: 'Streaming' },
    { key: 'c', name: 'Misc' },
  ], false);
  deepEqual(categorized.map((g) => g.label), ['AI', 'Streaming', 'Uncategorized']);

  const flat = groupPackSets([{ key: 'c', name: 'Misc' }], false);
  deepEqual(flat.map((g) => g.label), ['']);

  const builtinGames = groupPackSets([
    { key: 'category-games', name: 'Gaming Platforms' },
    { key: 'category-game-platforms-download', name: 'Game Download CDNs' },
  ], true);
  deepEqual(builtinGames.map((g) => g.label), ['Gaming']);
  deepEqual(builtinGames[0].sets.map((s) => s.key), ['category-game-platforms-download', 'category-games']);
  setLocale('zh-CN');
});

test('standard split matches both mainland rule sets across workspace languages', () => {
  const sets = [
    { id: 'domain', name: 'CN 域名' },
    { id: 'ip', name: 'CN IP Ranges' },
    { id: 'game-dl', name: '游戏下载 CDN' },
    { id: 'game-plat', name: '游戏平台' },
  ];
  for (const locale of ['zh-CN', 'en-US']) {
    setLocale(locale);
    const template = routingTemplates().find((item) => item.id === 'standard_split');
    const mainland = template.classifications.find((row) => row.ruleSetKeys.includes('geoip:cn'));
    deepEqual(templateRuleSetIds(mainland.ruleSetKeys, sets), ['domain', 'ip']);
    const gameDlIdx = template.classifications.findIndex((row) => row.ruleSetKeys.includes('category-game-platforms-download'));
    const gamesIdx = template.classifications.findIndex((row) => row.ruleSetKeys.includes('category-games'));
    ok(gameDlIdx >= 0 && gamesIdx > gameDlIdx, 'game download rules must precede gaming platform rules');
    deepEqual(templateRuleSetIds(template.classifications[gameDlIdx].ruleSetKeys, sets), ['game-dl']);
    deepEqual(templateRuleSetIds(template.classifications[gamesIdx].ruleSetKeys, sets), ['game-plat']);
    equal(template.classifications.at(-1).isFinal, true);
  }
  setLocale('zh-CN');
});

test('gaming preset reuses existing platform rules and rejects unrelated same-name sets', () => {
  const download = { id: 'dl', name: 'renamed', builtinKey: 'category-game-platforms-download', sourceKind: 'manual' };
  const platform = { id: 'services', name: 'services', builtinKey: 'category-games' };
  const legacy = { id: 'old-extra', builtinKey: 'game-download-extra' };
  const proxy = { kind: 'group', id: 'games' };
  const existing = { id: 'old', ruleSetIds: ['services'], outbound: proxy, isFinal: false };
  const final = { id: 'final', isFinal: true, ruleSetIds: [] };
  const newId = () => 'new';
  const sets = [download, platform, legacy];
  const result = gamePresetRules(sets, [existing, final], undefined, newId);
  deepEqual(result.rules[0].ruleSetIds, ['dl', 'old-extra']);
  deepEqual(result.rules[0].outbound, { kind: 'builtin', id: 'DIRECT' });
  deepEqual(result.rules.slice(1), [existing, final]);
  equal(gamePresetRules(sets, result.rules, proxy, newId).issue, 'pol.routing.gameExists');
  const direct = { ...result.rules[0], ruleSetIds: ['dl'] };
  deepEqual(gamePresetRules(sets, [existing, direct, final], proxy, newId).rules, [direct, existing, final]);
  const mixed = { ...direct, ruleSetIds: ['dl', 'other'] };
  equal(gamePresetRules(sets, [existing, mixed], proxy, newId).issue, 'pol.routing.gameExists');
  equal(gamePresetRules(sets, [], undefined, newId).issue, 'pol.routing.gameProxy');
  equal(gamePresetRules([{ id: 'custom', name: '游戏下载 CDN' }, platform], [], proxy, newId).issue, 'pol.routing.gameMissing');
});
