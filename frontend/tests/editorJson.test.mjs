import { deepEqual, equal, notEqual, throws } from 'node:assert/strict';
import { beforeEach, test } from 'node:test';
import { setLocale } from '../src/shared/i18nCore.ts';
import {
  atomToRuleLine, parseDNSJson, parseGroupJson, parseManualUrisJson, parseRuleSetJson,
  parseRoutingJson, reorderItems, ruleAtomLabel, serializeDNSJson, serializeGroupJson, serializeManualUrisJson,
  serializeRuleSetJson, serializeRoutingJson,
} from '../src/shared/editorJson.ts';

beforeEach(() => {
  setLocale('zh-CN');
});

const ref = (kind, id) => ({ kind, id });
const candidate = (kind, id, label) => ({ kind, id, label });

test('reorderItems moves an item to its destination without mutating the source', () => {
  const source = ['a', 'b', 'c', 'd'];
  deepEqual(reorderItems(source, 0, 2), ['b', 'c', 'a', 'd']);
  deepEqual(reorderItems(source, 3, 0), ['d', 'a', 'b', 'c']);
  deepEqual(source, ['a', 'b', 'c', 'd']);
  const copy = reorderItems(source, 1, 1);
  deepEqual(copy, source);
  notEqual(copy, source);
});
test('reorderItems clamps an out-of-range target and ignores an invalid source', () => {
  deepEqual(reorderItems(['a', 'b', 'c'], 0, 99), ['b', 'c', 'a']);
  deepEqual(reorderItems(['a', 'b', 'c'], 5, 0), ['a', 'b', 'c']);
});

test('proxy group JSON round-trips through refs and name hints', () => {
  const candidates = [candidate('node', 'n1', '香港 01'), candidate('source', 's1', 'WAP')];
  const value = { name: '工作', mode: 'select', selected: null, members: [ref('node', 'n1'), ref('source', 's1')] };
  const document = JSON.parse(serializeGroupJson(value, candidates));
  equal(document.members[0].name, '香港 01');
  deepEqual(parseGroupJson(serializeGroupJson(value, candidates), candidates), value);
});
test('proxy group JSON resolves { kind, name } uniquely and rejects unknown or ambiguous names', () => {
  const candidates = [candidate('node', 'n1', '香港 01'), candidate('node', 'n2', '新加坡 01')];
  deepEqual(parseGroupJson(JSON.stringify({ name: '组', members: [{ kind: 'node', name: '香港 01' }] }), candidates),
    { name: '组', mode: 'select', selected: null, members: [ref('node', 'n1')] });
  throws(() => parseGroupJson(JSON.stringify({ name: '组', members: [{ kind: 'node', name: '不存在' }] }), candidates), /找不到名为/);
  const ambiguous = [...candidates, candidate('node', 'n3', '香港 01')];
  throws(() => parseGroupJson(JSON.stringify({ name: '组', members: [{ kind: 'node', name: '香港 01' }] }), ambiguous), /不唯一/);
});
test('proxy group JSON validates mode, duplicates, and the selected member', () => {
  throws(() => parseGroupJson(JSON.stringify({ name: '组', mode: 'bad', members: [] })), /选择方式/);
  throws(() => parseGroupJson(JSON.stringify({ name: '', members: [] })), /名称不能为空/);
  throws(() => parseGroupJson(JSON.stringify({ name: '组', members: [ref('node', 'n1'), ref('node', 'n1')] })), /重复/);
  throws(() => parseGroupJson(JSON.stringify({ name: '组', mode: 'fixed', members: [], selected: ref('node', 'n9') })), /固定出口必须是已添加的成员/);
});

test('rule set JSON serializes canonical lines, bare arrays, and raw rule text', () => {
  const atoms = [{ kind: 'suffix', value: 'openai.com' }, { kind: 'cidr', value: '2001:db8::/32' }];
  equal(ruleAtomLabel(atoms[1]), 'IP-CIDR6');
  equal(atomToRuleLine(atoms[0]), 'DOMAIN-SUFFIX,openai.com');
  deepEqual(parseRuleSetJson(serializeRuleSetJson({ name: 'AI', atoms })), { name: 'AI', atoms });
  deepEqual(parseRuleSetJson('["DOMAIN,example.com", "IP-CIDR,192.0.2.0/24"]'),
    { name: '', atoms: [{ kind: 'domain', value: 'example.com' }, { kind: 'cidr', value: '192.0.2.0/24' }] });
  deepEqual(parseRuleSetJson('DOMAIN-SUFFIX,example.org\n# comment\nIP-CIDR6,2001:db8::/32'),
    { name: '', atoms: [{ kind: 'suffix', value: 'example.org' }, { kind: 'cidr', value: '2001:db8::/32' }] });
});
test('rule set JSON reports a clear line error for malformed rules', () => {
  throws(() => parseRuleSetJson('DOMAIN-SUFFIX'), /第 1 行/);
  throws(() => parseRuleSetJson('NOT-A-TYPE,value'), /未知规则类型/);
  throws(() => parseRuleSetJson('{ bad json'), /JSON 格式无效/);
});

test('routing JSON preserves existing classification ids and pins one final rule', () => {
  const ruleSets = [{ id: 'rs1', name: '国内直连' }, { id: 'rs2', name: 'AI 服务' }];
  const existing = [{ id: 'c1', name: '国内', ruleSetIds: ['rs1'], isFinal: false }];
  const value = {
    name: '分流', classifications: [
      { id: 'c1', name: '国内', ruleSetIds: ['rs1'], isFinal: false },
      { id: 'c2', name: 'AI', ruleSetIds: ['rs2'], isFinal: false },
      { id: '', name: '兜底', ruleSetIds: [], isFinal: true },
    ],
  };
  const parsed = parseRoutingJson(serializeRoutingJson(value), { ruleSets, existing });
  deepEqual(parsed, value);
  // A stripped id is recovered from the existing by-name index.
  const stripped = parseRoutingJson(JSON.stringify({ name: '分流', classifications: [
    { name: '国内', ruleSetIds: ['rs1'] }, { name: '兜底', isFinal: true },
  ] }), { ruleSets, existing });
  equal(stripped.classifications[0].id, 'c1');
});
test('routing JSON resolves rule set names and enforces the final-rule invariant', () => {
  const ruleSets = [{ id: 'rs1', name: '国内直连' }];
  const parsed = parseRoutingJson(JSON.stringify({ name: '分流', classifications: [
    { name: '兜底', isFinal: true },
    { name: '国内', ruleSets: ['国内直连'] },
  ] }), { ruleSets });
  deepEqual(parsed.classifications.map((row) => row.name), ['国内', '兜底']);
  deepEqual(parsed.classifications[0].ruleSetIds, ['rs1']);
  throws(() => parseRoutingJson(JSON.stringify({ name: '分流', classifications: [{ name: '国内' }] }), { ruleSets }), /只能有一个 isFinal/);
  throws(() => parseRoutingJson(JSON.stringify({ name: '分流', classifications: [
    { name: 'a', isFinal: true }, { name: 'b', isFinal: true },
  ] }), { ruleSets }), /只能有一个 isFinal/);
  throws(() => parseRoutingJson(JSON.stringify({ name: '分流', classifications: [
    { name: 'a', ruleSets: ['未知'] }, { name: '兜底', isFinal: true },
  ] }), { ruleSets }), /找不到规则集/);
});

test('DNS JSON round-trips and resolves rule set names in matches', () => {
  const policy = {
    name: 'DNS', defaultResolverId: 'res-cn',
    requirements: [{ id: 'req-direct', name: '国内直连' }, { id: 'req-proxy', name: '代理出口' }],
    resolvers: [
      { id: 'res-cn', name: '阿里 DNS', protocol: 'udp', address: '223.5.5.5:53', requirementId: 'req-direct' },
      { id: 'res-overseas', name: 'Cloudflare DoH', protocol: 'https', address: '1.1.1.1/dns-query', requirementId: 'req-proxy' },
    ],
    matches: [{ ruleSetId: 'rs1', resolverId: 'res-overseas' }],
  };
  deepEqual(parseDNSJson(serializeDNSJson(policy), { ruleSets: [{ id: 'rs1', name: '海外' }] }), policy);
  const named = parseDNSJson(JSON.stringify({ ...policy, matches: [{ ruleSet: '海外', resolverId: 'res-overseas' }] }),
    { ruleSets: [{ id: 'rs1', name: '海外' }] });
  deepEqual(named.matches, [{ ruleSetId: 'rs1', resolverId: 'res-overseas' }]);
});
test('DNS JSON validates protocol and every reference', () => {
  const base = {
    name: 'DNS',
    requirements: [{ id: 'req', name: '出口' }],
    resolvers: [{ id: 'r1', name: 'R1', protocol: 'udp', address: '1.1.1.1:53', requirementId: 'req' }],
    matches: [],
    defaultResolverId: 'r1',
  };
  throws(() => parseDNSJson(JSON.stringify({ ...base, resolvers: [{ ...base.resolvers[0], protocol: 'quic' }] })), /协议/);
  throws(() => parseDNSJson(JSON.stringify({ ...base, resolvers: [{ ...base.resolvers[0], requirementId: 'nope' }] })), /不存在的逻辑出口/);
  throws(() => parseDNSJson(JSON.stringify({ ...base, defaultResolverId: 'nope' })), /默认解析器不存在/);
  throws(() => parseDNSJson(JSON.stringify({ ...base, resolvers: [{ ...base.resolvers[0], bootstrapId: 'nope' }] })), /引导解析器不存在/);
  throws(() => parseDNSJson(JSON.stringify({ ...base, matches: [{ ruleSetId: 'rs1', resolverId: 'nope' }] }),
    { ruleSets: [{ id: 'rs1', name: '海外' }] }), /不存在的解析器/);
});

test('manual URI JSON accepts an object or a bare array and rejects empty entries', () => {
  deepEqual(parseManualUrisJson('{"uris":["anytls://a","anytls://b"]}'), { uris: ['anytls://a', 'anytls://b'] });
  deepEqual(parseManualUrisJson('["anytls://a"]'), { uris: ['anytls://a'] });
  deepEqual(JSON.parse(serializeManualUrisJson(['anytls://a'])), { uris: ['anytls://a'] });
  throws(() => parseManualUrisJson('{"uris":[]}'), /为空/);
  throws(() => parseManualUrisJson('{"uris":[""]}'), /无效/);
});

test('editor JSON validation errors render in English when locale is en-US', () => {
  setLocale('en-US');
  throws(() => parseGroupJson(JSON.stringify({ name: '', members: [] })), /name cannot be empty/i);
  throws(() => parseGroupJson(JSON.stringify({ name: 'Group', mode: 'bad', members: [] })), /selection mode/i);
  throws(() => parseRuleSetJson('{ bad json'), /Invalid JSON/i);
  throws(() => parseDNSJson(JSON.stringify({
    name: 'DNS',
    requirements: [{ id: 'req', name: 'Out' }],
    resolvers: [{ id: 'r1', name: 'R1', protocol: 'udp', address: '1.1.1.1:53', requirementId: 'req' }],
    matches: [],
    defaultResolverId: 'nope',
  })), /default resolver does not exist/i);
});
