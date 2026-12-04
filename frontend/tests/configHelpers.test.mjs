import { deepEqual, equal, ok } from 'node:assert/strict';
import { test } from 'node:test';
import { setLocale } from '../src/shared/i18nCore.ts';
import {
  buildOutboundOptions, createEmptyConfig, createGroupFromSource, ensureFinalRule, keyToRef, refToKey,
  reorderRoutingRules, standardPresetRoutingPolicy, STANDARD_PRESET_GROUP_ID,
} from '../src/features/configurations/configHelpers.ts';

test('createEmptyConfig builds valid blank and standard starter configurations', () => {
  setLocale('zh-CN');
  const blank = createEmptyConfig('空白', ['mihomo'], 'blank');
  equal(blank.name, '空白');
  equal(blank.targets?.length, 1);
  equal(blank.routingPolicyRef, '');
  equal(blank.dnsPolicyRef, '');
  deepEqual(blank.categoryBindings, {});
  deepEqual(blank.groups, []);

  const std = createEmptyConfig('标准', ['mihomo', 'singbox'], 'standard');
  equal(std.groups?.length, 1);
  equal(std.groups?.[0].id, STANDARD_PRESET_GROUP_ID);
  equal(std.routingPolicyRef, '');
  equal(std.dnsPolicyRef, '');

  const preset = standardPresetRoutingPolicy();
  equal(preset.policy.mode, 'replace');
  equal(preset.policy.localRules?.length, 1);
  equal(preset.policy.localRules?.[0].isFinal, true);
  deepEqual(preset.categoryBindings[preset.policy.localRules?.[0].id], {
    kind: 'group',
    id: std.groups?.[0].id,
  });
});

test('ensureFinalRule and reorderRoutingRules keep the final rule pinned at the bottom', () => {
  const rules = [
    { id: 'r1', name: 'Rule 1', ruleSetIds: ['rs1'], outbound: { kind: 'builtin', id: 'DIRECT' }, isFinal: false },
    { id: 'final', name: 'Final', ruleSetIds: ['should-clear'], outbound: { kind: 'builtin', id: 'DIRECT' }, isFinal: true },
    { id: 'r2', name: 'Rule 2', ruleSetIds: ['rs2'], outbound: { kind: 'builtin', id: 'REJECT' }, isFinal: false },
  ];
  const normalized = ensureFinalRule(rules);
  deepEqual(normalized.map((r) => r.id), ['r1', 'r2', 'final']);
  deepEqual(normalized[2].ruleSetIds, []);

  const reordered = reorderRoutingRules(normalized, 0, 1);
  deepEqual(reordered.map((r) => r.id), ['r2', 'r1', 'final']);
});

test('buildOutboundOptions includes DIRECT, REJECT, config groups, and scoped nodes', () => {
  const cfg = createEmptyConfig('Test', [], 'standard');
  const options = buildOutboundOptions(cfg, [{ id: 'n1', name: 'HK 01' }]);
  deepEqual(options.map((o) => o.key), [
    'builtin/DIRECT',
    'builtin/REJECT',
    'group/grp-proxy',
    'node/n1',
  ]);
  deepEqual(keyToRef('group/grp-proxy'), { kind: 'group', id: 'grp-proxy' });
  equal(refToKey({ kind: 'node', id: 'n1' }), 'node/n1');
});

test('createGroupFromSource adds the source to scope and creates a unique group', () => {
  const cfg = createEmptyConfig('Test', [], 'blank');
  const first = createGroupFromSource(cfg, { id: 's1', name: 'Airport A' }, 'select');
  ok(first.scope?.some((r) => r.kind === 'source' && r.id === 's1'));
  equal(first.groups?.length, 1);
  equal(first.groups?.[0].name, 'Airport A');
  equal(first.groups?.[0].mode, 'select');

  const second = createGroupFromSource(first, { id: 's1', name: 'Airport A' }, 'urltest');
  equal(second.scope?.length, 1);
  equal(second.groups?.length, 2);
  equal(second.groups?.[1].name, 'Airport A (2)');
  equal(second.groups?.[1].mode, 'urltest');
});
