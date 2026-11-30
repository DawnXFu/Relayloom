import { deepEqual, equal, notEqual } from 'node:assert/strict';
import { test } from 'node:test';
import { detectionCounts, diagnosticLabel, draftChanged, formatDiagnosticLocation, leaveDecision, subjectStatus, targetStatus } from '../src/shared/presentation.ts';

test('a draft detects ordered changes and becomes clean when an edit is undone', () => {
  const saved = { name: '工作', members: ['first', 'second'] };
  equal(draftChanged(saved, structuredClone(saved)), false);
  equal(draftChanged(saved, { ...saved, members: ['second', 'first'] }), true);
  equal(draftChanged(saved, { ...saved, name: '个人' }), true);
  equal(draftChanged(saved, { ...saved, name: saved.name }), false);
});

test('a guarded transition needs discard or a successful save', () => {
  equal(leaveDecision('stay', false), false);
  equal(leaveDecision('discard', false), true);
  equal(leaveDecision('save', false), false);
  equal(leaveDecision('save', true), true);
});

test('diagnostic labels explain known errors and retain unknown codes', () => {
  equal(diagnosticLabel('SUBSCRIPTION_PORT_CONFLICT'), '订阅端口冲突');
  equal(diagnosticLabel('KERNEL_BUSY'), '外部检测内核正忙');
  equal(diagnosticLabel('KERNEL_UNAPPROVED'), '内核摘要或版本未放行');
  equal(diagnosticLabel('NON_SUBSCRIPTION_PAGE').includes('网页内容'), true);
  equal(diagnosticLabel('NEW_DIAGNOSTIC'), 'NEW_DIAGNOSTIC');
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
});

test('target rendering distinguishes current, stale, and missing artifacts', () => {
  equal(targetStatus('current').color, 'success');
  deepEqual(targetStatus('stale'), { text: '继续交付旧产物', color: 'warning' });
  equal(targetStatus('missing').text, '暂无有效产物');
  notEqual(targetStatus('missing').text, targetStatus(undefined).text);
});
