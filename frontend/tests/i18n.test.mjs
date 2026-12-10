import { deepEqual, equal, notEqual, ok } from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import {
  detectLocale, format, getLocale, hasKey, normalizeLocale, resolveLanguage, setLocale, t, tk,
} from '../src/shared/i18nCore.ts';

const read = (locale) => JSON.parse(readFileSync(new URL(`../../locales/${locale}.json`, import.meta.url), 'utf8'));
const zh = read('zh-CN');
const en = read('en-US');
const placeholders = (text) => [...text.matchAll(/\{(\w+)\}/g)].map((match) => match[1]).sort();

test('both dictionaries define exactly the same keys', () => {
  const zhKeys = Object.keys(zh).sort();
  const enKeys = Object.keys(en).sort();
  const missingInEnglish = zhKeys.filter((key) => !(key in en));
  const missingInChinese = enKeys.filter((key) => !(key in zh));
  deepEqual(missingInEnglish, [], 'keys missing from en-US');
  deepEqual(missingInChinese, [], 'keys missing from zh-CN');
  ok(zhKeys.length > 0, 'the dictionary must not be empty');
});

test('every key interpolates the same placeholders in both languages', () => {
  for (const key of Object.keys(zh)) {
    deepEqual(placeholders(zh[key]), placeholders(en[key]), `placeholder mismatch for ${key}`);
  }
});

test('no shipped label is blank', () => {
  for (const key of Object.keys(zh)) {
    // Diagnostic codes without a suggested action deliberately carry an empty
    // third line; every other string must render something.
    if (key.endsWith('.action')) continue;
    notEqual(zh[key].trim(), '', `${key} is empty in zh-CN`);
    notEqual(en[key].trim(), '', `${key} is empty in en-US`);
  }
});

test('format replaces known placeholders and leaves unknown ones alone', () => {
  equal(format('已导入 {count} 个节点', { count: 3 }), '已导入 3 个节点');
  equal(format('{a} 和 {b}', { a: 'x' }), 'x 和 {b}');
  equal(format('没有占位符'), '没有占位符');
});

test('switching locale changes every subsequent lookup', () => {
  setLocale('zh-CN');
  equal(getLocale(), 'zh-CN');
  const chinese = t('common.save');
  setLocale('en-US');
  equal(getLocale(), 'en-US');
  const english = t('common.save');
  notEqual(chinese, english);
  equal(english, en['common.save']);
  setLocale('zh-CN');
});

test('a key built at runtime falls back to the supplied text', () => {
  setLocale('zh-CN');
  equal(tk('diag.KERNEL_BUSY.reason', undefined, '原文'), zh['diag.KERNEL_BUSY.reason']);
  equal(tk('diag.NOT_A_REAL_CODE.reason', undefined, '原文'), '原文');
  equal(hasKey('diag.KERNEL_BUSY.reason'), true);
  equal(hasKey('diag.NOT_A_REAL_CODE.reason'), false);
});

test('language tags resolve the way the window and the tray menu expect', () => {
  equal(normalizeLocale('zh-Hans-CN'), 'zh-CN');
  equal(normalizeLocale('zh-TW'), 'zh-CN');
  equal(normalizeLocale('en-GB'), 'en-US');
  equal(normalizeLocale('ja-JP'), 'en-US');
  equal(normalizeLocale(''), 'en-US');
  equal(resolveLanguage('en-US'), 'en-US');
  equal(resolveLanguage('zh-CN'), 'zh-CN');
  equal(resolveLanguage('auto'), detectLocale());
  equal(resolveLanguage(undefined), detectLocale());
  ok(['zh-CN', 'en-US'].includes(detectLocale()));
});

test('diagnostic codes referenced by the Go switch all have a dictionary entry', () => {
  const codes = [
    'KERNEL_BUSY', 'KERNEL_NOT_CONFIGURED', 'KERNEL_UNAPPROVED', 'KERNEL_VALIDATION_FAILED',
    'SUBSCRIPTION_PORT_CONFLICT', 'SUBSCRIPTION_PORT_DENIED', 'DELIVERY_UNAVAILABLE',
    'GENERATION_STALE', 'BINDING_MISSING', 'MISSING_REFERENCE',
    'DNS_BOOTSTRAP_CYCLE', 'EMPTY_GROUP', 'EMPTY_SOURCE', 'EXPANSION_LIMIT', 'ARTIFACT_LIMIT',
    'TASK_INTERRUPTED', 'DETECTION_TIMEOUT', 'NON_SUBSCRIPTION_PAGE', 'SOURCE_NETWORK_FAILED',
    'SOURCE_AUTH_FAILED', 'SOURCE_GONE', 'SOURCE_HTTP_FAILED', 'SOURCE_BODY_INVALID',
    'SOURCE_ENCODING_UNSUPPORTED', 'EMPTY_INPUT', 'INVALID_ENCODING', 'INVALID_YAML_SUBSCRIPTION',
    'INVALID_JSON_SUBSCRIPTION', 'NO_COMPLETE_RECORDS', 'UNSUPPORTED_PROTOCOL',
    'UNSUPPORTED_RECORD_FIELDS', 'INVALID_URI', 'INVALID_CONNECTION', 'INPUT_LIMIT', 'RECORD_LIMIT',
    'PROBE_ENDPOINT_NOT_CONFIGURED', 'PROBE_CONNECTION_INCOMPATIBLE', 'PROBE_START_FAILED',
    'TCP_PROBE_INDETERMINATE', 'TCP_PROBE_REJECTED', 'UDP_PROBE_INDETERMINATE',
    'TARGET_INCOMPATIBLE', 'TARGET_RULE_INCOMPATIBLE', 'TARGET_DNS_INCOMPATIBLE',
    'TARGET_DNS_BOOTSTRAP_INCOMPATIBLE',
  ];
  for (const code of codes) {
    for (const field of ['label', 'reason', 'impact']) {
      ok(hasKey(`diag.${code}.${field}`), `missing diag.${code}.${field}`);
    }
  }
});

test('Root updates i18nCore synchronously before re-rendering on saved effectiveLanguage', () => {
  const source = readFileSync(new URL('../src/main.tsx', import.meta.url), 'utf8');
  const applyIndex = source.indexOf('applyLocale(next)');
  const setIndex = source.indexOf('setLocale(next)');
  ok(applyIndex > 0, 'main.tsx must call applyLocale(next) before updating React state');
  ok(setIndex > applyIndex, 'main.tsx must call applyLocale(next) before setLocale(next)');
  ok(source.includes('if (isLocale(effective)) syncLocale(effective)'),
    'main.tsx must apply effectiveLanguage through syncLocale');
});
