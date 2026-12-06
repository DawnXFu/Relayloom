import { deepEqual, equal, ok } from 'node:assert/strict';
import { test } from 'node:test';
import { setLocale } from '../src/shared/i18nCore.ts';
import {
  buildCompositionGroup,
  buildConfigurationSummary,
  effectiveDnsDefinition,
  effectiveRoutingRules,
} from '../src/features/configurations/presentation/configurationViewModels.ts';
import {
  buildRuleSetCatalogItem,
  collectRuleSetUsage,
} from '../src/features/resources/presentation/ruleSetViewModels.ts';

test('collectRuleSetUsage derives routing, DNS, and configuration references without a config-scoped model', () => {
  setLocale('zh-CN');
  const ruleSets = [{ id: 'rs-a' }, { id: 'rs-b' }];
  const routing = [
    {
      id: 'rp-1',
      name: '分流 A',
      localRules: [{ name: '本地规则', ruleSetIds: ['rs-a'] }],
      subscriptionRules: [{ name: '订阅规则', ruleSetIds: ['rs-a', 'rs-b'] }],
    },
  ];
  const dns = [
    {
      id: 'dp-1',
      name: 'DNS A',
      localDns: { matches: [{ ruleSetId: 'rs-a', resolverId: 'resolver-1' }] },
      subscriptionDns: { matches: [] },
    },
  ];
  const configs = [
    { id: 'cfg-1', name: '配置一', routingPolicyRef: 'rp-1' },
    { id: 'cfg-2', name: '配置二', dnsPolicyRef: 'dp-1' },
    { id: 'cfg-3', name: '配置三' },
  ];

  const usage = collectRuleSetUsage(ruleSets, routing, dns, configs);
  const usageA = usage.get('rs-a');
  const usageB = usage.get('rs-b');

  deepEqual(usageA.routing, [{ id: 'rp-1', name: '分流 A', ruleNames: ['本地规则', '订阅规则'] }]);
  deepEqual(usageA.dns, [{ id: 'dp-1', name: 'DNS A', matchCount: 1 }]);
  deepEqual(usageA.configurations, [
    { id: 'cfg-1', name: '配置一' },
    { id: 'cfg-2', name: '配置二' },
  ]);

  deepEqual(usageB.routing, [{ id: 'rp-1', name: '分流 A', ruleNames: ['订阅规则'] }]);
  deepEqual(usageB.dns, []);
  deepEqual(usageB.configurations, [{ id: 'cfg-1', name: '配置一' }]);

  const item = buildRuleSetCatalogItem({ id: 'rs-a', name: '规则集 A', sourceKind: 'manual', atoms: [] }, usageA);
  equal(item.referenceCount, 3);
  deepEqual(item.referencedByPolicyNames, ['分流 A', 'DNS A']);
  deepEqual(item.referencedByConfigNames, ['配置一', '配置二']);
});

test('effective policy projections mirror backend follow/overlay/replace and DNS layering', () => {
  setLocale('zh-CN');
  const local = [{ id: 'l-1', name: '本地', ruleSetIds: ['rs-a'], isFinal: false }];
  const subscription = [{ id: 's-1', name: '订阅', ruleSetIds: [], isFinal: true }];

  deepEqual(
    effectiveRoutingRules({ id: 'p', name: 'p', mode: 'follow', localRules: local, subscriptionRules: subscription }).map((row) => row.layer),
    ['subscription'],
  );
  deepEqual(
    effectiveRoutingRules({ id: 'p', name: 'p', mode: 'overlay', localRules: local, subscriptionRules: subscription }).map((row) => row.layer),
    ['local', 'subscription'],
  );
  deepEqual(
    effectiveRoutingRules({ id: 'p', name: 'p', mode: 'replace', localRules: local, subscriptionRules: subscription }).map((row) => row.layer),
    ['local'],
  );

  const localDns = { enabled: true, resolvers: [{ id: 'r-1', name: 'Local', protocol: 'udp', address: '1.1.1.1' }], matches: [], defaultResolverId: 'r-1' };
  const subscriptionDns = { enabled: true, resolvers: [{ id: 'r-2', name: 'Sub', protocol: 'udp', address: '8.8.8.8' }], matches: [], defaultResolverId: 'r-2' };
  equal(
    effectiveDnsDefinition({ id: 'd', name: 'd', mode: 'follow', localDns, subscriptionDns }).definition.defaultResolverId,
    'r-2',
  );
  equal(
    effectiveDnsDefinition({ id: 'd', name: 'd', mode: 'local', localDns, subscriptionDns }).definition.defaultResolverId,
    'r-1',
  );
});

test('composition view models resolve bindings and expose unbound and missing policy states', () => {
  setLocale('zh-CN');
  const routingPolicy = {
    id: 'rp-1',
    configId: 'cfg-1',
    name: '工作区分流',
    mode: 'replace',
    localRules: [
      { id: 'cat-1', name: '分类一', ruleSetIds: ['rs-a'], outbound: { kind: 'builtin', id: 'DIRECT' }, isFinal: false },
      { id: 'cat-final', name: '兜底', ruleSetIds: [], outbound: { kind: 'group', id: 'grp-1' }, isFinal: true },
    ],
    subscriptionRules: [],
  };
  const dnsPolicy = {
    id: 'dp-1',
    configId: 'cfg-1',
    name: '工作区 DNS',
    mode: 'local',
    localDns: {
      enabled: true,
      defaultResolverId: 'res-1',
      resolvers: [{
        id: 'res-1',
        name: '主力解析器',
        protocol: 'https',
        address: 'https://example.com/dns-query',
        outbound: { kind: 'group', id: 'grp-1' },
      }],
      matches: [],
    },
    subscriptionDns: { enabled: false, defaultResolverId: '', resolvers: [], matches: [] },
  };
  const tree = {
    remote: false,
    hasOrigin: false,
    sources: [],
    members: [],
  };
  const base = {
    id: 'cfg-1',
    name: '配置一',
    revision: 'rev-1',
    scope: [],
    groups: [{ id: 'grp-1', name: '主力代理', mode: 'select', members: [] }],
    targets: [],
  };
  const bound = buildCompositionGroup(
    {
      ...base,
      routingPolicyRef: 'rp-1',
      categoryBindings: {
        'cat-1': { kind: 'builtin', id: 'DIRECT' },
        'cat-final': { kind: 'group', id: 'grp-1' },
      },
      dnsPolicyRef: 'dp-1',
      resolverOutboundBindings: { 'res-1': { kind: 'group', id: 'grp-1' } },
    },
    tree,
    [],
    routingPolicy,
    dnsPolicy,
  );

  equal(bound.routing.state, 'bound');
  equal(bound.routing.ruleCount, 2);
  equal(bound.routing.previewRules[0].outboundMissing, false);
  equal(bound.routing.finalOutboundLabel, '主力代理');
  equal(bound.routing.finalOutboundMissing, false);
  equal(bound.dns.state, 'bound');
  equal(bound.dns.resolvers[0].outboundLabel, '主力代理');
  equal(bound.dns.defaultResolverLabel, '主力解析器');

  const missing = buildCompositionGroup(
    { ...base, routingPolicyRef: 'rp-deleted', dnsPolicyRef: 'dp-deleted' },
    tree,
    [],
    undefined,
    undefined,
  );
  equal(missing.routing.state, 'missing');
  equal(missing.dns.state, 'missing');
  ok(missing.routing.modeLabel.includes('不存在'));
  ok(missing.dns.modeLabel.includes('不存在'));

  const unbound = buildCompositionGroup({ ...base }, tree, [], undefined, undefined);
  equal(unbound.routing.state, 'unbound');
  equal(unbound.dns.state, 'unbound');

  const summary = buildConfigurationSummary(
    { ...base, routingPolicyRef: 'rp-1', dnsPolicyRef: 'dp-1' },
    tree,
    {},
    {},
    routingPolicy,
    dnsPolicy,
  );
  ok(summary.routingSummary.includes('工作区分流'));
  ok(summary.routingSummary.includes('2'));
  ok(summary.dnsSummary.includes('工作区 DNS'));

  const missingSummary = buildConfigurationSummary(
    { ...base, routingPolicyRef: 'rp-deleted', dnsPolicyRef: 'dp-deleted' },
    tree,
    {},
    {},
    undefined,
    undefined,
  );
  ok(missingSummary.routingSummary.includes('缺失'));
  ok(missingSummary.dnsSummary.includes('缺失'));
});
