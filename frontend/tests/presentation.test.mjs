import { deepEqual, equal, notEqual } from 'node:assert/strict';
import { test } from 'node:test';
import { detectionCounts, diagnosticLabel, draftChanged, leaveDecision, targetStatus } from '../src/shared/presentation.ts';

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
  equal(diagnosticLabel('NEW_DIAGNOSTIC'), 'NEW_DIAGNOSTIC');
});

test('detection keeps partial success, failed, untested and indeterminate separate', () => {
  deepEqual(detectionCounts(undefined), []);
  deepEqual(detectionCounts({ allPass: 0, partialPass: 2, allFail: 3, notTested: 4, indeterminate: 5 })
    .map(({ label, count }) => [label, count]), [
    ['全部通过', 0], ['部分通过', 2], ['全部失败', 3], ['未检测', 4], ['无法确认', 5],
  ]);
});

test('target rendering distinguishes current, stale and missing artifacts', () => {
  equal(targetStatus('current').color, 'success');
  deepEqual(targetStatus('stale'), { text: '继续交付旧产物', color: 'warning' });
  equal(targetStatus('missing').text, '暂无有效产物');
  notEqual(targetStatus('missing').text, targetStatus(undefined).text);
});
