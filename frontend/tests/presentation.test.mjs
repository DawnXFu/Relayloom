import { deepEqual, equal, notEqual, ok } from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { beforeEach, test } from 'node:test';
import { getLocale, setLocale } from '../src/shared/i18nCore.ts';
import {
  defaultDetectionTargets, detectionCounts, detectionUrlHost, diagnosticLabel, draftChanged, draftEquals,
  formatDiagnosticLocation, formatDuration, formatLogTime, latencyDisplay, leaveDecision, logMatches,
  logMatcher, missingKindLabel, missingReferenceLabel, refreshSummary, sameNameReplacement, subjectStatus,
  targetStatus, validDetectionTargetName, validDetectionTargetUrl,
} from '../src/shared/presentation.ts';

beforeEach(() => {
  setLocale('zh-CN');
});

test('a draft detects ordered changes and becomes clean when an edit is undone', () => {
  const saved = { name: '工作', members: ['first', 'second'] };
  equal(draftChanged(saved, structuredClone(saved)), false);
  equal(draftChanged(saved, { ...saved, members: ['second', 'first'] }), true);
  equal(draftChanged(saved, { ...saved, name: '个人' }), true);
  equal(draftChanged(saved, { ...saved, name: saved.name }), false);
  equal(draftEquals(saved, structuredClone(saved)), true);
  equal(draftEquals(saved, { ...saved, name: '个人' }), false);
});

test('useVersionedDraft defaults equals to draftEquals (not inverted draftChanged)', () => {
  const source = readFileSync(new URL('../src/shared/useVersionedDraft.ts', import.meta.url), 'utf8');
  ok(source.includes('options.equals ?? draftEquals'));
  equal(source.includes('options.equals ?? draftChanged'), false);
});

test('a guarded transition needs discard or a successful save', () => {
  equal(leaveDecision('stay', false), false);
  equal(leaveDecision('discard', false), true);
  equal(leaveDecision('save', false), false);
  equal(leaveDecision('save', true), true);
});

test('diagnostic labels explain known errors and retain unknown codes', () => {
  equal(diagnosticLabel('SUBSCRIPTION_PORT_CONFLICT'), '订阅端口冲突');
  equal(diagnosticLabel('KERNEL_BUSY'), '当前检测任务正忙，请稍候');
  equal(diagnosticLabel('KERNEL_UNAPPROVED'), '内置检测组件校验未通过');
  equal(diagnosticLabel('NON_SUBSCRIPTION_PAGE').includes('网页内容'), true);
  equal(diagnosticLabel('NEW_DIAGNOSTIC'), 'NEW_DIAGNOSTIC');
});

test('missing references show the saved name or a kind label, never the raw id', () => {
  equal(missingReferenceLabel('rule_set', { kind: 'rule_set', name: 'AI 服务' }), '已缺失 · 原名「AI 服务」');
  equal(missingReferenceLabel('rule_set', { kind: 'rule_set', name: 'AI 服务' }, { prefix: false }), '原名「AI 服务」');
  equal(missingReferenceLabel('rule_set', undefined), '已删除的规则集');
  equal(missingReferenceLabel(undefined, { kind: 'proxy_group' }), '已删除的代理组');
  const label = missingReferenceLabel('rule_set', { kind: 'rule_set', name: '' });
  equal(label.includes('56bb74da'), false);
  equal(label, '已删除的规则集');
  equal(missingKindLabel('proxy_node'), '节点');
  equal(missingKindLabel('unknown_kind'), '资源');
});

test('same-name replacement requires a matching live kind and name', () => {
  const tombstones = { kind: 'rule_set', name: 'AI 服务' };
  equal(sameNameReplacement(tombstones, [{ kind: 'rule_set', label: 'AI 服务' }])?.label, 'AI 服务');
  equal(sameNameReplacement(tombstones, [{ kind: 'proxy_node', label: 'AI 服务' }]), undefined);
  equal(sameNameReplacement(tombstones, [{ kind: 'rule_set', label: '国内直连' }]), undefined);
  equal(sameNameReplacement(undefined, [{ kind: 'rule_set', label: 'AI 服务' }]), undefined);
});

test('subject status surfaces missing references and errors on main list rows', () => {
  equal(subjectStatus('g1', []).text, '正常');
  equal(subjectStatus('g1', [{ subject: 'g1', code: 'EMPTY_GROUP', severity: 'warning' }]).color, 'warning');
  equal(subjectStatus('g1', [
    { subject: 'g1', code: 'EMPTY_GROUP', severity: 'warning' },
    { subject: 'g1', code: 'MISSING_REFERENCE', severity: 'error' },
  ]).text, '引用缺失');
});

test('detection keeps partial success, failed, untested and indeterminate separate', () => {
  deepEqual(detectionCounts(undefined), []);
  deepEqual(detectionCounts({ allPass: 0, partialPass: 2, allFail: 3, notTested: 4, indeterminate: 5 })
    .map(({ label, count }) => [label, count]), [
    ['全部通过', 0], ['部分通过', 2], ['全部失败', 3], ['未检测', 4], ['无法确认', 5],
  ]);
});

test('diagnostic locations become readable Chinese instead of internal paths', () => {
  const names = new Map([['s1', 'WAP'], ['g1', '主代理组'], ['g2', '二级组'], ['r1', '国内直连'], ['p1', '分流策略']]);
  equal(formatDiagnosticLocation('tasks/t1', 's1', names), '来源「WAP」的连通性检测');
  equal(formatDiagnosticLocation('entries/e1', 's1', names), '来源「WAP」的解析与刷新');
  equal(formatDiagnosticLocation('members/g2', 'g1', names), '「二级组」的组成员');
  equal(formatDiagnosticLocation('classifications/r1', 'p1', names), '「国内直连」的分流项');
  equal(formatDiagnosticLocation('dnsMatches', 'p1', names), '「分流策略」的 DNS 匹配项');
  equal(formatDiagnosticLocation('subscriptionPort', 'workspace', names), '本机订阅端口');
  equal(formatDiagnosticLocation(undefined, 's1', names), '当前对象');
  equal(formatDiagnosticLocation('scope/unknown', 'cfg', names), '配置范围');
  equal(formatDiagnosticLocation('tasks/t1', 'unknown', names), '订阅来源的连通性检测');
  equal(formatDiagnosticLocation('groups/g1', 'cfg1', names), '代理组「主代理组」');
  equal(formatDiagnosticLocation('groups/g1/members', 'edge1', names), '「主代理组」的组成员');
  equal(formatDiagnosticLocation('groups/unknown', 'cfg1', names), '代理组');
  const withConfig = new Map([...names, ['cfg1', '主力配置'], ['t1', 'Mihomo']]);
  equal(formatDiagnosticLocation('targets', 'cfg1', withConfig), '「主力配置」的交付目标');
  equal(formatDiagnosticLocation('targets/t1', 'cfg1', withConfig), '「Mihomo」的交付目标');
  equal(formatDiagnosticLocation('targets', 'unknown', names), '交付目标');
});

test('target rendering distinguishes current, stale, and missing artifacts', () => {
  equal(targetStatus('current').color, 'success');
  deepEqual(targetStatus('stale'), { text: '继续交付旧产物', color: 'warning' });
  equal(targetStatus('missing').text, '暂无有效产物');
  notEqual(targetStatus('missing').text, targetStatus(undefined).text);
});

test('passed probes use traffic-light latency steps', () => {
  deepEqual(latencyDisplay({ tcpState: 'pass', latencyMs: 86.4 }), { text: '86 ms', tone: 'good', short: '86 ms' });
  equal(latencyDisplay({ tcpState: 'pass', latencyMs: 200 }).tone, 'fair');
  equal(latencyDisplay({ tcpState: 'pass', latencyMs: 500 }).tone, 'fair');
  deepEqual(latencyDisplay({ tcpState: 'pass', latencyMs: 501 }), { text: '501 ms', tone: 'slow', short: '501 ms' });
  equal(latencyDisplay({ tcpState: 'pass' }).text, '通过');
});

test('failed and unconfirmed probes never render a zero latency', () => {
  for (const result of [
    { tcpState: 'fail', latencyMs: 0, reason: 'TCP_PROBE_REJECTED' },
    { tcpState: 'indeterminate', latencyMs: 0, reason: 'TCP_PROBE_INDETERMINATE' },
    { tcpState: 'fail', latencyMs: 0, reason: 'DETECTION_TIMEOUT' },
    { tcpState: 'fail', latencyMs: 0, reason: 'PROBE_CONNECTION_INCOMPATIBLE' },
    { tcpState: 'fail', latencyMs: 0 },
    { tcpState: 'indeterminate', latencyMs: 0 },
  ]) {
    const view = latencyDisplay(result);
    equal(view.tone, 'bad');
    equal(view.text.includes('0 ms'), false);
    equal(view.short.includes('0 ms'), false);
  }
  equal(latencyDisplay({ tcpState: 'fail', latencyMs: 0, reason: 'TCP_PROBE_REJECTED' }).text, '✕ 失败');
  equal(latencyDisplay({ tcpState: 'indeterminate', latencyMs: 0, reason: 'TCP_PROBE_INDETERMINATE' }).text, '✕ 不可达');
  equal(latencyDisplay({ tcpState: 'fail', latencyMs: 0, reason: 'DETECTION_TIMEOUT' }).text, '✕ 超时');
  equal(latencyDisplay({ tcpState: 'indeterminate', latencyMs: 0, reason: 'PROBE_CONNECTION_INCOMPATIBLE' }).text, '✕ 不支持');
  equal(latencyDisplay({ tcpState: 'fail', latencyMs: 0, reason: 'PROBE_KERNEL_UNSUPPORTED_PROTOCOL' }).text, '✕ 不支持');
  equal(latencyDisplay({ tcpState: 'fail', latencyMs: 0, reason: 'KERNEL_NOT_CONFIGURED' }).text, '✕ 内核未就绪');
  equal(latencyDisplay({ tcpState: 'fail', latencyMs: 0, reason: 'KERNEL_UNAPPROVED' }).text, '✕ 内核未就绪');
});

test('refresh interval and single detection URL read naturally', () => {
  equal(refreshSummary(0), '关闭自动刷新');
  equal(refreshSummary(60), '每 1 小时自动刷新');
  equal(refreshSummary(360), '每 6 小时自动刷新');
  equal(refreshSummary(1440), '每 1 天自动刷新');
  equal(refreshSummary(45), '每 45 分钟自动刷新');
  equal(detectionUrlHost(undefined), '默认地址');
  equal(detectionUrlHost('https://www.gstatic.com/generate_204'), 'www.gstatic.com');
  equal(detectionUrlHost('not a url'), 'not a url');
});

test('log rows use compact duration and same-day clock', () => {
  equal(formatDuration(undefined), '');
  equal(formatDuration(820), '820 ms');
  equal(formatDuration(2140), '2.1s');
  const now = new Date('2026-11-30T22:00:00');
  equal(formatLogTime('2026-11-30T08:05:09', now), '08:05:09');
  equal(formatLogTime('2026-11-29T08:05:09', now), '11/29 08:05:09');
  equal(formatLogTime('not-a-date', now), 'not-a-date');
});

test('untested probes and running detections stay neutral', () => {
  deepEqual(latencyDisplay(undefined), { text: '未检测', tone: 'muted', short: '未检测' });
  deepEqual(latencyDisplay({ tcpState: 'not_tested', latencyMs: 0 }), { text: '未检测', tone: 'muted', short: '未检测' });
  deepEqual(latencyDisplay({ tcpState: 'pass', latencyMs: 12 }, true), { text: '检测中', tone: 'muted', short: '检测中' });
});

test('log filters match text, respect case, and survive an invalid regex', () => {
  const entry = { title: '检测单个连接 WAP', subject: 'WAP', detail: '1376 ms（通过）', code: 'PROBE_START_FAILED', category: 'detection', level: 'info' };
  equal(logMatches(entry, logMatcher('wap')), true);
  equal(logMatches(entry, logMatcher('WAP', { caseSensitive: true })), true);
  equal(logMatches(entry, logMatcher('wap', { caseSensitive: true })), false);
  equal(logMatches(entry, logMatcher('1376', { regex: true })), true);
  const invalid = logMatcher('([', { regex: true });
  equal(invalid.invalid, true);
  equal(invalid.matches('a ([ b'), true);
  equal(logMatches(entry, logMatcher('')), true);
});

test('detection targets validate names and HTTPS addresses', () => {
  const defaults = defaultDetectionTargets();
  deepEqual(defaults.map((target) => target.name), ['Google', 'Cloudflare', 'Apple']);
  equal(validDetectionTargetName('GitHub'), true);
  equal(validDetectionTargetName('   '), false);
  equal(validDetectionTargetName('x'.repeat(49)), false);
  equal(validDetectionTargetUrl('https://github.com/robots.txt'), true);
  equal(validDetectionTargetUrl('http://127.0.0.1:8080/health'), true);
  equal(validDetectionTargetUrl('http://example.com/generate_204'), false);
  equal(validDetectionTargetUrl('https://example.com/x?a=1'), false);
  equal(validDetectionTargetUrl('not a url'), false);
});

test('0039 diagnostic codes translate in both locales and keep dictionary parity', () => {
  const zh = JSON.parse(readFileSync(new URL('../../locales/zh-CN.json', import.meta.url), 'utf8'));
  const en = JSON.parse(readFileSync(new URL('../../locales/en-US.json', import.meta.url), 'utf8'));
  const placeholders = (text) => [...text.matchAll(/\{(\w+)\}/g)].map((m) => m[1]).sort();

  const zhKeys = Object.keys(zh).sort();
  const enKeys = Object.keys(en).sort();
  deepEqual(zhKeys, enKeys);
  for (const key of zhKeys) {
    deepEqual(placeholders(zh[key]), placeholders(en[key]), `placeholder mismatch for ${key}`);
    if (!key.endsWith('.action')) {
      notEqual(zh[key].trim(), '', `${key} is empty in zh-CN`);
      notEqual(en[key].trim(), '', `${key} is empty in en-US`);
    }
  }

  const codes = [
    'MIHOMO_TOP_LEVEL_FIELD_RETAINED',
    'MIHOMO_UNUSED_PROVIDER',
    'AMBIGUOUS_MIHOMO_REFERENCE',
    'UNSUPPORTED_MIHOMO_FIELD',
    'MIHOMO_FINAL_RULE_REQUIRED',
    'MIHOMO_RULES_REQUIRED',
    'INVALID_RULE_FILE',
    'CONFIGURATION_UPDATING',
    'UPSTREAM_OBJECT_NOT_FOUND',
  ];
  const previous = getLocale();
  try {
    for (const code of codes) {
      for (const field of ['label', 'reason', 'impact', 'action']) {
        const key = `diag.${code}.${field}`;
        ok(zh[key]?.trim(), `missing zh-CN ${key}`);
        ok(en[key]?.trim(), `missing en-US ${key}`);
      }
      setLocale('zh-CN');
      const zhLabel = diagnosticLabel(code);
      notEqual(zhLabel, code);
      equal(zhLabel, zh[`diag.${code}.label`]);

      setLocale('en-US');
      const enLabel = diagnosticLabel(code);
      notEqual(enLabel, code);
      equal(enLabel, en[`diag.${code}.label`]);
      notEqual(zhLabel, enLabel);
    }
  } finally {
    setLocale(previous);
  }
});

test('presentation helpers render English labels when locale is en-US', () => {
  setLocale('en-US');
  equal(diagnosticLabel('SUBSCRIPTION_PORT_CONFLICT'), 'Subscription port conflict');
  equal(diagnosticLabel('KERNEL_BUSY'), 'A detection task is already running');
  equal(subjectStatus('g1', []).text, 'Healthy');
  equal(targetStatus('stale').color, 'warning');
  notEqual(targetStatus('stale').text, '继续交付旧产物');
  notEqual(refreshSummary(0), '关闭自动刷新');
  notEqual(latencyDisplay(undefined).text, '未检测');
});
