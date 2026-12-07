import { deepEqual, equal, ok } from 'node:assert/strict';
import { test } from 'node:test';
import { setLocale } from '../src/shared/i18nCore.ts';
import {
  bindingStateLabel,
  bindingStateTone,
  buildRoutingCatalogItem,
  countPolicyReferences,
  filterRoutingCatalogItems,
  insertLocalRule,
  localLayerEditable,
  makeFinalRule,
  makeLocalRule,
  mapPolicyUsage,
  moveLocalRule,
  moveRuleSetReference,
  projectRoutingRows,
  reconcileRuleSetReferences,
  removeLocalRule,
  removeRuleSetReference,
  resolveRoutingScope,
  routingModeLabel,
  routingUpstreamMissing,
  stripLocalFinal,
  switchRoutingMode,
  utf8ByteLength,
  validatePolicyCopyName,
  validateRoutingDraft,
} from '../src/features/routing/presentation/routingViewModels.ts';

function rule(id, name, ruleSetIds = [], isFinal = false) {
  return { id, name, ruleSetIds, isFinal };
}

function policy(overrides = {}) {
  return {
    id: 'rp-1',
    name: '分流策略',
    mode: 'replace',
    localRules: [],
    subscriptionRules: [],
    origin: null,
    ...overrides,
  };
}

test('routing mode labels distinguish a missing upstream origin', () => {
  setLocale('zh-CN');
  equal(routingModeLabel('follow', true), '仅用上游规则');
  equal(routingModeLabel('follow', false), '仅用上游规则（无上游）');
  equal(routingModeLabel('overlay', true), '本地规则优先');
  equal(routingModeLabel('replace', true), '仅用本地规则');
  equal(routingModeLabel('unknown', true), '尚未选择分流策略');
});

test('effective rule projection follows/overlay/replace and handles an empty upstream', () => {
  setLocale('zh-CN');
  const local = [rule('l-1', '本地', ['rs-a']), rule('l-final', '本地兜底', [], true)];
  const subscription = [rule('s-1', '订阅', ['rs-b']), rule('s-final', '订阅兜底', [], true)];

  const follow = projectRoutingRows(policy({
    mode: 'follow',
    localRules: local,
    subscriptionRules: subscription,
    origin: { sourceConfigId: 'cfg-1' },
  }));
  deepEqual(follow.map((row) => [row.rule.name, row.layer, row.editable]), [
    ['订阅', 'subscription', false],
    ['订阅兜底', 'subscription', false],
  ]);

  const overlay = projectRoutingRows(policy({
    mode: 'overlay',
    localRules: local,
    subscriptionRules: subscription,
    origin: { sourceConfigId: 'cfg-1' },
  }));
  deepEqual(overlay.map((row) => [row.rule.name, row.layer, row.editable]), [
    ['本地', 'local', true],
    ['订阅', 'subscription', false],
    ['订阅兜底', 'subscription', false],
  ]);

  const replace = projectRoutingRows(policy({ mode: 'replace', localRules: local, subscriptionRules: subscription }));
  deepEqual(replace.map((row) => row.rule.name), ['本地', '本地兜底']);

  deepEqual(projectRoutingRows(policy({ mode: 'follow', subscriptionRules: [], origin: null })), []);
  ok(routingUpstreamMissing(policy({ mode: 'overlay', origin: null })));
  ok(!routingUpstreamMissing(policy({ mode: 'replace', origin: null })));
});

test('catalog items summarize references, effective rules, and the final fallback', () => {
  setLocale('zh-CN');
  const item = buildRoutingCatalogItem(policy({
    mode: 'overlay',
    localRules: [rule('l-1', '本地', ['rs-a']), rule('l-final', '本地兜底', [], true)],
    subscriptionRules: [rule('s-1', '订阅', ['rs-b']), rule('s-final', '订阅兜底', [], true)],
    origin: { sourceConfigId: 'cfg-1' },
  }), 3);

  equal(item.referenceCount, 3);
  equal(item.effectiveRuleCount, 2);
  equal(item.finalName, '订阅兜底');
  equal(item.upstreamMissing, false);
  equal(item.modeLabel, '本地规则优先');

  const empty = buildRoutingCatalogItem(policy({
    mode: 'follow',
    localRules: [rule('l-final', '本地兜底', [], true)],
    subscriptionRules: [],
    origin: null,
  }));
  equal(empty.upstreamMissing, true);
  equal(empty.effectiveRuleCount, 0);
  equal(empty.finalName, '未设置');

  const withMissing = buildRoutingCatalogItem(policy({
    mode: 'replace',
    localRules: [rule('cat-a', '内网', ['rs-a', 'rs-gone']), rule('cat-final', '兜底', [], true)],
  }), 0, new Set(['rs-a']));
  equal(withMissing.missingRuleSetCount, 1);

  equal(countPolicyReferences('rp-1', [
    { routingPolicyRef: 'rp-1' },
    { routingPolicyRef: 'rp-2' },
    { routingPolicyRef: 'rp-1' },
    {},
  ]), 2);

  const filtered = filterRoutingCatalogItems([
    { ...item, name: '办公分流' },
    { ...empty, name: '订阅分流' },
  ], '办公');
  deepEqual(filtered.map((entry) => entry.name), ['办公分流']);
});

test('draft validation accepts a complete replace policy', () => {
  setLocale('zh-CN');
  const issues = validateRoutingDraft(policy({
    name: '完整策略',
    mode: 'replace',
    localRules: [
      rule('cat-a', '内网', ['rs-a']),
      rule('cat-final', '兜底', [], true),
    ],
  }));
  deepEqual(issues.map((issue) => issue.code), []);
});

test('draft validation rejects each structural failure branch', () => {
  setLocale('zh-CN');
  const base = {
    name: '策略',
    mode: 'replace',
    localRules: [rule('cat-final', '兜底', [], true)],
    subscriptionRules: [],
    origin: null,
  };
  const codesFor = (overrides) => validateRoutingDraft(policy(overrides)).map((issue) => issue.code);

  ok(codesFor({ ...base, name: '  ' }).includes('name_required'));
  ok(codesFor({ ...base, name: 'x'.repeat(161) }).includes('name_too_long'));
  ok(codesFor({
    ...base,
    localRules: [rule('dup', '本地', ['rs-a']), rule('cat-final', '兜底', [], true)],
    subscriptionRules: [rule('dup', '订阅', ['rs-b']), rule('sub-final', '订阅兜底', [], true)],
  }).includes('duplicate_rule_id'));
  ok(codesFor({
    ...base,
    localRules: [rule('cat-a', '', []), rule('cat-final', '兜底', [], true)],
  }).includes('rule_name_required'));
  ok(codesFor({
    ...base,
    localRules: [rule('cat-a', '无规则集', []), rule('cat-final', '兜底', [], true)],
  }).includes('rule_set_required'));
  ok(codesFor({
    ...base,
    localRules: [rule('cat-a', '内网', ['rs-a'])],
  }).includes('final_missing'));
  ok(codesFor({
    ...base,
    localRules: [
      rule('cat-final-a', '兜底 A', [], true),
      rule('cat-final-b', '兜底 B', [], true),
    ],
  }).includes('multiple_final'));
  ok(codesFor({
    ...base,
    localRules: [
      rule('cat-final', '兜底', [], true),
      rule('cat-a', '内网', ['rs-a']),
    ],
  }).includes('final_not_last'));
  ok(codesFor({
    ...base,
    mode: 'overlay',
    localRules: [rule('cat-a', '内网', ['rs-a']), rule('cat-local-final', '本地兜底', [], true)],
    origin: null,
  }).includes('local_final_not_allowed'));
  ok(codesFor({
    ...base,
    mode: 'overlay',
    localRules: [rule('cat-a', '内网', ['rs-a'])],
    subscriptionRules: [],
    origin: null,
  }).includes('upstream_required'));
  ok(codesFor({
    ...base,
    mode: 'follow',
    localRules: [],
    subscriptionRules: [rule('sub-1', '订阅', ['rs-b'])],
    origin: { sourceConfigId: 'cfg-1' },
  }).includes('final_missing'));
});

test('replace mode requires a local final even when the layer is empty', () => {
  setLocale('zh-CN');
  const codesFor = (overrides) => validateRoutingDraft(policy(overrides)).map((issue) => issue.code);

  ok(codesFor({ mode: 'replace', localRules: [] }).includes('final_missing'));
  deepEqual(codesFor({
    mode: 'replace',
    localRules: [rule('final-only', '兜底', [], true)],
  }), []);

  const overlayNoUpstream = codesFor({
    mode: 'overlay',
    localRules: [rule('cat-a', '内网', ['rs-a'])],
    subscriptionRules: [],
    origin: null,
  });
  ok(overlayNoUpstream.includes('upstream_required'));
  ok(!overlayNoUpstream.includes('final_missing'));
});

test('names are limited by UTF-8 bytes and the copy name rejects schemes', () => {
  setLocale('zh-CN');
  const codesFor = (overrides) => validateRoutingDraft(policy(overrides)).map((issue) => issue.code);
  const finalRule = rule('final', '兜底', [], true);

  equal(utf8ByteLength('分'.repeat(53)), 159);
  deepEqual(codesFor({ name: '分'.repeat(53), localRules: [finalRule] }), []);
  ok(codesFor({ name: '分'.repeat(54), localRules: [finalRule] }).includes('name_too_long'));
  // The service trims before validating, so trailing spaces do not count.
  ok(!codesFor({ name: `${'x'.repeat(160)}  `, localRules: [finalRule] }).includes('name_too_long'));
  ok(codesFor({
    name: '策略',
    localRules: [rule('long', 'x'.repeat(161), ['rs-a']), finalRule],
  }).includes('rule_name_too_long'));

  deepEqual(validatePolicyCopyName('x://bad'), [
    { code: 'copy_name_invalid', key: 'pol.validation.copyNameInvalid' },
  ]);
  ok(validatePolicyCopyName('x'.repeat(161)).some((issue) => issue.code === 'name_too_long'));
  deepEqual(validatePolicyCopyName(' 合法名称 '), []);
});

test('final fallbacks reject rule sets and follow validates its dormant local layer', () => {
  setLocale('zh-CN');
  const codesFor = (overrides) => validateRoutingDraft(policy(overrides)).map((issue) => issue.code);

  ok(codesFor({
    mode: 'replace',
    localRules: [rule('final', '兜底', ['rs-a'], true)],
  }).includes('final_rule_set_not_allowed'));

  const upstream = [rule('sub-a', '订阅', ['rs-b']), rule('sub-final', '订阅兜底', [], true)];
  const base = {
    mode: 'follow',
    origin: { sourceConfigId: 'cfg-1' },
    subscriptionRules: upstream,
  };
  ok(codesFor({
    ...base,
    localRules: [rule('dormant-a', '本地', [])],
  }).includes('rule_set_required'));
  ok(codesFor({
    ...base,
    localRules: [rule('dormant-final', '本地兜底', [], true), rule('dormant-a', '本地', ['rs-a'])],
  }).includes('final_not_last'));
  ok(codesFor({
    ...base,
    localRules: [rule('dormant-final-a', '甲', [], true), rule('dormant-final-b', '乙', [], true)],
  }).includes('multiple_final'));
  deepEqual(codesFor({
    ...base,
    localRules: [rule('dormant-a', '本地', ['rs-a']), rule('dormant-final', '本地兜底', [], true)],
  }), []);
});

test('overlay exposes an explicit repair for an illegal local final', () => {
  setLocale('zh-CN');
  const a = rule('a', 'A', ['rs-a']);
  const final = rule('final', '兜底', [], true);

  deepEqual(stripLocalFinal([a, final]).map((item) => item.id), ['a']);
  deepEqual(stripLocalFinal([a]).map((item) => item.id), ['a']);
});

test('local rule insertion, movement, and deletion preserve the single pinned final', () => {
  setLocale('zh-CN');
  const a = rule('a', 'A', ['rs-a']);
  const b = rule('b', 'B', ['rs-b']);
  const final = rule('final', '兜底', [], true);

  deepEqual(insertLocalRule([a, final], b).map((item) => item.id), ['a', 'b', 'final']);
  deepEqual(insertLocalRule([a, final], rule('second-final', '第二兜底', [], true)).map((item) => item.id), ['a', 'final']);
  deepEqual(insertLocalRule([a, b], final).map((item) => item.id), ['a', 'b', 'final']);

  deepEqual(moveLocalRule([a, b, final], 0, 1).map((item) => item.id), ['b', 'a', 'final']);
  deepEqual(moveLocalRule([a, b, final], 0, 2).map((item) => item.id), ['a', 'b', 'final']);
  deepEqual(moveLocalRule([a, b, final], 2, 0).map((item) => item.id), ['a', 'b', 'final']);

  deepEqual(removeLocalRule([a, final], 'final').map((item) => item.id), ['a', 'final']);
  deepEqual(removeLocalRule([a, final], 'a').map((item) => item.id), ['final']);

  equal(localLayerEditable('replace'), true);
  equal(localLayerEditable('overlay'), true);
  equal(localLayerEditable('follow'), false);

  const overlay = switchRoutingMode(policy({ mode: 'replace', localRules: [a, final] }), 'overlay');
  equal(overlay.mode, 'overlay');
  deepEqual(overlay.localRules.map((item) => item.id), ['a']);

  deepEqual(makeFinalRule('f', '兜底'), { id: 'f', name: '兜底', ruleSetIds: [], outbound: { kind: 'builtin', id: 'DIRECT' }, isFinal: true });
  deepEqual(makeLocalRule('l', '分类'), { id: 'l', name: '分类', ruleSetIds: [], outbound: { kind: 'builtin', id: 'DIRECT' }, isFinal: false });
});

test('policy usage maps binding states and target summaries', () => {
  setLocale('zh-CN');
  const views = mapPolicyUsage([
    { configId: 'cfg-1', configName: '配置一', bindingState: 'ok', targetSummary: ['Mihomo'] },
    { configId: 'cfg-2', configName: '配置二', bindingState: 'missing_binding', targetSummary: [] },
    { configId: 'cfg-3', configName: '配置三', bindingState: 'missing_policy' },
    { configId: 'cfg-4', configName: '配置四', bindingState: 'incompatible' },
  ]);

  deepEqual(views.map((item) => [item.configId, item.stateLabel]), [
    ['cfg-1', '绑定完整'],
    ['cfg-2', '缺少出口绑定'],
    ['cfg-3', '策略缺失'],
    ['cfg-4', '不兼容'],
  ]);
  deepEqual(views[0].targets, ['Mihomo']);
  equal(bindingStateTone('ok'), 'success');
  equal(bindingStateTone('missing_binding'), 'warn');
  equal(bindingStateTone('missing_policy'), 'danger');
  equal(bindingStateLabel('ok'), '绑定完整');
});

test('configScopeId resolves a bound policy, an unbound config, or a missing reference', () => {
  setLocale('zh-CN');
  const found = policy({ id: 'rp-1' });
  const bound = resolveRoutingScope({ id: 'cfg-1', name: '配置一', routingPolicyRef: 'rp-1' }, [found]);
  equal(bound.state, 'bound');
  equal(bound.policy.id, 'rp-1');
  equal(bound.config.id, 'cfg-1');

  const unbound = resolveRoutingScope({ id: 'cfg-2', name: '配置二' }, [found]);
  equal(unbound.state, 'unbound');

  const missing = resolveRoutingScope({ id: 'cfg-3', name: '配置三', routingPolicyRef: 'rp-gone' }, [found]);
  equal(missing.state, 'missing');
  equal(missing.ref, 'rp-gone');

  equal(resolveRoutingScope(undefined, [found]), undefined);
});

test('classifications keep a saved rule-set order with append, move, and single removal', () => {
  const saved = ['remote-a', 'inline-lan', 'geo-cn'];
  // Selecting a new set appends it; re-selecting an existing one keeps its slot.
  deepEqual(reconcileRuleSetReferences(saved, [...saved, 'remote-b']), [...saved, 'remote-b']);
  deepEqual(reconcileRuleSetReferences(saved, ['remote-a', 'geo-cn', 'inline-lan']), saved);
  // A picker that reports the ordered selection without the first entry removes
  // only that entry and preserves the relative order of the rest.
  deepEqual(reconcileRuleSetReferences(saved, ['inline-lan', 'geo-cn']), ['inline-lan', 'geo-cn']);

  deepEqual(moveRuleSetReference(saved, 0, 2), ['inline-lan', 'geo-cn', 'remote-a']);
  deepEqual(moveRuleSetReference(saved, 2, 0), ['geo-cn', 'remote-a', 'inline-lan']);
  deepEqual(moveRuleSetReference(saved, 0, 0), saved);
  deepEqual(moveRuleSetReference(saved, 5, 0), saved);

  deepEqual(removeRuleSetReference(saved, 'inline-lan'), ['remote-a', 'geo-cn']);
  deepEqual(removeRuleSetReference(saved, 'missing'), saved);
  deepEqual(saved, ['remote-a', 'inline-lan', 'geo-cn']);
});
