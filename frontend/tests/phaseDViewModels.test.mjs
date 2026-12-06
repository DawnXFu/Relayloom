import { deepEqual, equal, ok } from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { setLocale } from '../src/shared/i18nCore.ts';
import { matchesSourceSearch, splitNodeCardFields } from '../src/features/sources/presentation/nodeCardModel.ts';
import { analyzeConfigGroups, filterConfigGroups } from '../src/features/groups/presentation/groupViewModels.ts';
import {
  UNCATEGORIZED_FILTER,
  buildRuleSetCatalogItem,
  collectRuleSetCategories,
  filterRuleSetCatalogItems,
  formatRuleSetUsageMeta,
  groupRuleSetCatalogItems,
} from '../src/features/resources/presentation/ruleSetViewModels.ts';

test('splitNodeCardFields strictly separates protocol, encryption/transport, and other parameters', () => {
  setLocale('zh-CN');

  deepEqual(
    splitNodeCardFields({ protocol: 'anytls', transport: '', tls: true, udp: true, manual: false }),
    {
      protocol: 'anytls',
      encryptionTransport: 'TLS',
      parameters: 'UDP',
    },
  );

  deepEqual(
    splitNodeCardFields({ protocol: 'vless', transport: 'ws+reality', tls: false, udp: false, manual: false }),
    {
      protocol: 'vless',
      encryptionTransport: 'ws · Reality',
      parameters: '—',
    },
  );

  // Deduplicates TLS when both tls=true and transport contains tls
  deepEqual(
    splitNodeCardFields({ protocol: 'trojan', transport: 'ws+tls', tls: true, udp: true, manual: true }),
    {
      protocol: 'trojan',
      encryptionTransport: 'ws · TLS',
      parameters: 'UDP · 自建',
    },
  );

  deepEqual(
    splitNodeCardFields({ protocol: 'ss', transport: 'tcp', tls: false, udp: true }),
    {
      protocol: 'ss',
      encryptionTransport: 'TCP',
      parameters: 'UDP',
    },
  );

  // Configuration-owned nodes may lack protocol/transport metadata while exposing managed state
  deepEqual(
    splitNodeCardFields({ managed: true }),
    {
      protocol: '—',
      encryptionTransport: '—',
      parameters: '订阅管理',
    },
  );
  deepEqual(
    splitNodeCardFields({ managed: false }),
    {
      protocol: '—',
      encryptionTransport: '—',
      parameters: '人工管理',
    },
  );
});

test('matchesSourceSearch matches source name, node name, and node protocol case-insensitively', () => {
  const nodes = [
    { name: '香港 IEPL 01', protocol: 'anytls' },
    { name: 'Japan Tokyo', protocol: 'hysteria2' },
  ];
  equal(matchesSourceSearch('', '机场订阅', nodes), true);
  equal(matchesSourceSearch('机场', '机场订阅', nodes), true);
  equal(matchesSourceSearch('iepl', '机场订阅', nodes), true);
  equal(matchesSourceSearch('HYSTERIA2', '机场订阅', nodes), true);
  equal(matchesSourceSearch('singapore', '机场订阅', nodes), false);
});

test('analyzeConfigGroups detects empty groups, cycles, unavailable members, and missing fixed outbounds', () => {
  const groups = [
    {
      id: 'g-ok',
      name: '主力节点',
      mode: 'select',
      members: [{ kind: 'source', id: 'src-1' }, { kind: 'builtin', id: 'DIRECT' }],
    },
    {
      id: 'g-empty',
      name: '空组',
      mode: 'urltest',
      members: [],
    },
    {
      id: 'g-cycle-a',
      name: '循环 A',
      mode: 'select',
      members: [{ kind: 'group', id: 'g-cycle-b' }],
    },
    {
      id: 'g-cycle-b',
      name: '循环 B',
      mode: 'select',
      members: [{ kind: 'group', id: 'g-cycle-a' }],
    },
    {
      id: 'g-fixed-bad',
      name: '固定异常',
      mode: 'fixed',
      members: [{ kind: 'node', id: 'node-missing' }],
      selected: { kind: 'node', id: 'node-missing' },
    },
    {
      id: 'g-invalid-edge',
      name: '边缘失效',
      mode: 'select',
      members: [{ kind: 'node', id: 'node-1' }],
    },
  ];

  const diag = analyzeConfigGroups(
    groups,
    new Set(['src-1']),
    new Set(['node-1']),
    [{ groupId: 'g-invalid-edge', target: { kind: 'node', id: 'node-1' }, invalidatedAt: '2026-12-04T00:00:00Z' }],
  );

  equal(diag.get('g-ok')?.hasWarning, false);
  equal(diag.get('g-empty')?.empty, true);
  equal(diag.get('g-empty')?.hasWarning, true);
  equal(diag.get('g-cycle-a')?.hasCycle, true);
  equal(diag.get('g-cycle-b')?.hasCycle, true);
  equal(diag.get('g-fixed-bad')?.missingRefCount, 1);
  equal(diag.get('g-fixed-bad')?.fixedMissing, true);
  equal(diag.get('g-invalid-edge')?.missingRefCount, 1);

  equal(filterConfigGroups(groups, 'urltest').length, 1);
  equal(filterConfigGroups(groups, '循环').length, 2);
});

test('buildRuleSetCatalogItem and filterRuleSetCatalogItems aggregate references, previews, and filters', () => {
  setLocale('zh-CN');
  const usage = {
    routing: [{ id: 'rp-1', name: '主分流', ruleNames: ['国内直连'] }],
    dns: [{ id: 'dp-1', name: '主 DNS', matchCount: 1 }],
    configurations: [{ id: 'cfg-1', name: '办公主力' }],
  };

  const manualAtoms = Array.from({ length: 45 }, (_, idx) => ({
    kind: 'domain',
    value: `host-${idx}.example.com`,
  }));
  const rsManual = { id: 'rs-cn', name: 'CN Domains', sourceKind: 'manual', atoms: manualAtoms };
  const rsRemote = {
    id: 'rs-remote',
    name: 'Dual Remote',
    sourceKind: 'remote',
    remoteVariants: {
      mihomo: { url: 'https://example.com/mihomo.mrs', format: 'mihomo_mrs', matchKind: 'domain' },
      singbox: { url: 'https://example.com/singbox.srs', format: 'singbox_binary', matchKind: 'domain' },
    },
  };

  const itemManual = buildRuleSetCatalogItem(rsManual, usage);
  const itemRemote = buildRuleSetCatalogItem(rsRemote);

  equal(itemManual.referenceCount, 2);
  deepEqual(itemManual.usedByRoutingNames, ['国内直连']);
  equal(itemManual.usedByDnsCount, 1);
  deepEqual(itemManual.referencedByPolicyNames, ['主分流', '主 DNS']);
  deepEqual(itemManual.referencedByConfigNames, ['办公主力']);
  equal(itemManual.totalAtoms, 45);
  equal(itemManual.previewLines.length, 40);
  ok(formatRuleSetUsageMeta(itemManual).some((line) => line.includes('国内直连')));

  equal(itemRemote.referenceCount, 0);
  equal(itemRemote.previewLines.length, 2);
  ok(formatRuleSetUsageMeta(itemRemote).length === 1);

  const items = [itemManual, itemRemote];
  equal(filterRuleSetCatalogItems(items, '', 'remote').length, 1);
  equal(filterRuleSetCatalogItems(items, 'Dual', 'all').length, 1);
  equal(filterRuleSetCatalogItems(items, '办公主力', 'all').length, 1);

  const catA = buildRuleSetCatalogItem({ id: 'rs-a', name: 'Netflix', category: '流媒体', sourceKind: 'geo' });
  const catB = buildRuleSetCatalogItem({ id: 'rs-b', name: 'OpenAI', category: 'AI 服务', sourceKind: 'geo' });
  const catNone = buildRuleSetCatalogItem({ id: 'rs-c', name: 'Custom', sourceKind: 'manual' });
  const catItems = [catA, catB, catNone];

  deepEqual(collectRuleSetCategories(catItems, ['自定义', '流媒体']), ['AI 服务', '流媒体', '自定义'].sort((a, b) => a.localeCompare(b)));
  const groups = groupRuleSetCatalogItems(catItems);
  equal(groups.length, 3);
  equal(groups.at(-1)?.key, UNCATEGORIZED_FILTER);
  equal(groups.at(-1)?.items.length, 1);
  equal(filterRuleSetCatalogItems(catItems, '', 'all', '流媒体').length, 1);
  equal(filterRuleSetCatalogItems(catItems, '', 'all', UNCATEGORIZED_FILTER).length, 1);
  equal(filterRuleSetCatalogItems(catItems, 'AI 服务', 'all', 'all').length, 1);
});

test('Phase D feature files avoid hardcoded hex colors, gradients, and wire routes cleanly', () => {
  const phaseDFiles = [
    '../src/shared/ownedResourceAction.tsx',
    '../src/features/sources/presentation/NodeCard.tsx',
    '../src/features/sources/SourceNodes.tsx',
    '../src/features/sources/SourcesPage.tsx',
    '../src/features/groups/GroupsPage.tsx',
    '../src/features/resources/RuleSetsPage.tsx',
    '../src/features/logs/ActivityLogsPage.tsx',
    '../src/features/settings/WorkspaceSettings.tsx',
    '../src/features/settings/KernelManagerCard.tsx',
  ];

  for (const rel of phaseDFiles) {
    const text = readFileSync(new URL(rel, import.meta.url), 'utf8');
    const hexMatch = text.match(/#[0-9a-fA-F]{3,8}\b/g);
    equal(hexMatch, null, `${rel} contains hardcoded hex color(s): ${hexMatch?.join(', ')}`);
  }

  for (const cssRel of ['../src/styles/features.css', '../src/ui/ui.css']) {
    const css = readFileSync(new URL(cssRel, import.meta.url), 'utf8');
    equal(/(?:linear|radial|conic)-gradient\s*\(/i.test(css), false, `${cssRel} must not use CSS gradients`);
  }

  const appShell = readFileSync(new URL('../src/AppShell.tsx', import.meta.url), 'utf8');
  ok(appShell.includes('<SourcesPage />'));
  ok(appShell.includes('<GroupsPage />'));
  ok(appShell.includes('<RuleSetsPage />'));
  ok(appShell.includes('<ActivityLogsPage />'));
  ok(appShell.includes('<WorkspaceSettingsPanel />'));

  const pending = readFileSync(new URL('../src/AppShell.tsx', import.meta.url), 'utf8');
  ok(pending.includes('<RoutingPoliciesPage />'));
  ok(pending.includes('<DnsPoliciesPage />'));
});
