import { deepEqual, equal, ok } from 'node:assert/strict';
import { test } from 'node:test';
import { setLocale } from '../src/shared/i18nCore.ts';
import {
  buildCompositionGroup,
  buildConfigurationSummary,
  buildDeliveryTargetView,
  buildDiagnosticView,
} from '../src/features/configurations/presentation/configurationViewModels.ts';

const sampleConfig = {
  id: 'cfg-1',
  name: '办公主力配置',
  revision: 'rev-1',
  scope: [
    { kind: 'source', id: 'src-1' },
    { kind: 'node', id: 'node-extra' },
  ],
  groups: [
    {
      id: 'grp-proxy',
      name: '主力代理',
      mode: 'select',
      members: [{ kind: 'source', id: 'src-1' }, { kind: 'builtin', id: 'DIRECT' }],
    },
  ],
  routingPolicyRef: 'rp-1',
  categoryBindings: {
    'r-1': { kind: 'builtin', id: 'DIRECT' },
    'r-final': { kind: 'group', id: 'grp-proxy' },
  },
  dnsPolicyRef: 'dp-1',
  resolverOutboundBindings: {
    'dns-1': { kind: 'builtin', id: 'DIRECT' },
  },
  targets: [
    { id: 'tgt-mihomo', format: 'mihomo' },
    { id: 'tgt-singbox', format: 'singbox' },
    { id: 'tgt-uri', format: 'uri_base64' },
  ],
};

const sampleRoutingPolicy = {
  id: 'rp-1',
  configId: 'cfg-1',
  name: '工作区分流',
  mode: 'overlay',
  localRules: [
    { id: 'r-1', name: '本地直连', ruleSetIds: ['rs-cn'], outbound: { kind: 'builtin', id: 'DIRECT' }, isFinal: false },
  ],
  subscriptionRules: [
    { id: 'r-sub', name: '订阅规则', ruleSetIds: [], isFinal: false },
    { id: 'r-final', name: '兜底流量', ruleSetIds: [], outbound: { kind: 'group', id: 'grp-proxy' }, isFinal: true },
  ],
};

const sampleDnsPolicy = {
  id: 'dp-1',
  name: '工作区 DNS',
  mode: 'local',
  localDns: {
    enabled: true,
    defaultResolverId: 'dns-1',
    resolvers: [
      { id: 'dns-1', name: '阿里 DoH', protocol: 'https', address: 'https://dns.alidns.com/dns-query' },
    ],
    matches: [{ ruleSetId: 'rs-cn', resolverId: 'dns-1' }],
  },
  subscriptionDns: { enabled: false, defaultResolverId: '', resolvers: [], matches: [] },
};

const sampleTree = {
  remote: true,
  hasOrigin: true,
  routingMode: 'overlay',
  dnsMode: 'local',
  localRouting: [
    { id: 'r-1', name: '本地直连', ruleSetIds: ['rs-cn'], isFinal: false },
  ],
  localDns: sampleDnsPolicy.localDns,
  sources: [
    {
      id: 'src-1',
      name: '订阅来源 A',
      remote: true,
      managed: true,
      missing: false,
      nodes: [
        { id: 'n-1', name: '香港 01', managed: true, missing: false },
        { id: 'n-2', name: '日本 01', managed: true, missing: false },
        { id: 'n-old', name: '已下线节点', managed: true, missing: true },
      ],
    },
  ],
  members: [
    { groupId: 'grp-proxy', target: { kind: 'source', id: 'src-1' } },
    { groupId: 'grp-proxy', target: { kind: 'node', id: 'n-old' }, invalidatedAt: '2026-12-03T10:00:00Z' },
  ],
};

test('buildConfigurationSummary computes counts, policy summaries, and compact target health pills', () => {
  setLocale('zh-CN');
  const summary = buildConfigurationSummary(
    sampleConfig,
    sampleTree,
    {
      'tgt-mihomo': { state: 'current', diagnostics: [] },
      'tgt-singbox': {
        state: 'stale',
        diagnostics: [{ code: 'MISSING_REFERENCE', severity: 'warning', subject: 'cfg-1', reason: '缺少节点', impact: '保留旧产物' }],
      },
      'tgt-uri': { state: 'missing', diagnostics: [] },
    },
    { mihomo: 'Mihomo YAML', singbox: 'sing-box JSON', uri_base64: '节点订阅' },
    sampleRoutingPolicy,
    sampleDnsPolicy,
  );

  equal(summary.sourceCount, 1);
  equal(summary.nodeCount, 2);
  equal(summary.groupCount, 1);
  equal(summary.isRemote, true);
  equal(summary.hasIssues, true);
  ok(summary.routingSummary.includes('工作区分流'));
  ok(summary.routingSummary.includes('3'));
  ok(summary.dnsSummary.includes('工作区 DNS'));
  ok(summary.dnsSummary.includes('1'));

  equal(summary.targets[0].state, 'ready');
  equal(summary.targets[0].tone, 'success');
  equal(summary.targets[0].shortLabel, '✓ Mihomo YAML');

  equal(summary.targets[1].state, 'warning');
  equal(summary.targets[1].tone, 'warning');
  equal(summary.targets[1].shortLabel, '! sing-box JSON · 警告');
  ok(summary.targets[1].tooltip.length > 0);

  equal(summary.targets[2].state, 'pending');
  equal(summary.targets[2].tone, 'neutral');
  equal(summary.targets[2].shortLabel, '• 节点订阅 · 待生成');
});

test('buildCompositionGroup maps read-only sources, groups, routing layers, and DNS resolvers', () => {
  setLocale('zh-CN');
  const comp = buildCompositionGroup(
    sampleConfig,
    sampleTree,
    [{ id: 'n-1', name: '香港 01' }],
    sampleRoutingPolicy,
    sampleDnsPolicy,
    new Map([['rs-cn', '国内直连规则集']]),
  );

  equal(comp.sources.sourceCount, 1);
  equal(comp.sources.nodeCount, 2);
  equal(comp.sources.items[0].activeNodeCount, 2);

  equal(comp.groups.groupCount, 1);
  equal(comp.groups.items[0].invalidCount, 1);

  equal(comp.routing.state, 'bound');
  equal(comp.routing.policyName, '工作区分流');
  equal(comp.routing.mode, 'overlay');
  equal(comp.routing.ruleCount, 3);
  equal(comp.routing.previewRules[0].layer, 'local');
  equal(comp.routing.previewRules[1].layer, 'subscription');
  equal(comp.routing.previewRules[2].isFinal, true);
  equal(comp.routing.previewRules[2].outboundLabel, '主力代理');
  equal(comp.routing.finalOutboundLabel, '主力代理');
  equal(comp.routing.previewRules[0].ruleSetNames[0], '国内直连规则集');

  equal(comp.dns.state, 'bound');
  equal(comp.dns.policyName, '工作区 DNS');
  equal(comp.dns.enabled, true);
  equal(comp.dns.mode, 'local');
  equal(comp.dns.resolverCount, 1);
  equal(comp.dns.matchCount, 1);
  equal(comp.dns.defaultResolverLabel, '阿里 DoH');
  equal(comp.dns.resolvers[0].isDefault, true);
});

test('buildDeliveryTargetView and buildDiagnosticView wire diagnostics and repair returnTo intents', () => {
  setLocale('zh-CN');
  const names = new Map([['cfg-1', '办公主力配置'], ['rs-cn', '国内直连规则集']]);
  const view = buildDeliveryTargetView({
    target: { id: 'tgt-singbox', format: 'singbox' },
    formatLabel: 'sing-box JSON',
    artifact: {
      state: 'stale',
      digest: 'sha256:abc',
      lastSuccess: '2026-12-03T12:00:00Z',
      diagnostics: [{ code: 'MISSING_REFERENCE', subjectId: 'cfg-1', targetId: 'tgt-singbox', field: 'references/rs-cn' }],
    },
    subscription: { state: 'enabled', port: 28490 },
    subscriptionUrl: 'http://127.0.0.1:28490/s/secretToken',
    configDiagnostics: [
      {
        id: 'd-1',
        code: 'MISSING_REFERENCE',
        severity: 'error',
        subject: 'cfg-1',
        targetId: 'tgt-singbox',
        fieldPath: 'references/rs-cn',
        reason: '规则集不存在',
        impact: '已保留旧产物',
      },
    ],
    names,
    configId: 'cfg-1',
  });

  equal(view.artifactTone, 'warning');
  equal(view.subscriptionEnabled, true);
  equal(view.subscriptionUrl, 'http://127.0.0.1:28490/s/secretToken');
  equal(view.canExport, true);
  equal(view.diagnostics.length, 1);
  equal(view.diagnostics[0].severity, 'error');
  deepEqual(view.diagnostics[0].repairIntent, {
    page: 'rulesets',
    configScopeId: 'cfg-1',
    returnTo: { page: 'configurations', objectId: 'cfg-1' },
  });

  const portDiag = buildDiagnosticView(
    {
      id: 'd-port',
      code: 'SUBSCRIPTION_PORT_CONFLICT',
      severity: 'error',
      subject: 'workspace',
      fieldPath: 'subscriptionPort',
      reason: '端口被占用',
      impact: '订阅服务不可用',
    },
    names,
    'cfg-1',
  );
  deepEqual(portDiag.repairIntent, {
    page: 'settings',
    returnTo: { page: 'configurations', objectId: 'cfg-1' },
  });

  // A denied port has the same remedy as a taken one — change the port — so it
  // must route to Settings too, even when the diagnostic carries no field path.
  const deniedDiag = buildDiagnosticView(
    {
      id: 'd-denied',
      code: 'SUBSCRIPTION_PORT_DENIED',
      severity: 'error',
      subject: 'workspace',
      reason: '端口不可用',
      impact: '订阅服务不可用',
    },
    names,
    'cfg-1',
  );
  deepEqual(deniedDiag.repairIntent, {
    page: 'settings',
    returnTo: { page: 'configurations', objectId: 'cfg-1' },
  });
});
