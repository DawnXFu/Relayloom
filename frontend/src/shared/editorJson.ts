// Pure, DOM-free helpers for the dual-pane editors and their Node unit tests.
//
// Everything here is plain data in / plain data out so it can be exercised with
// `node --test` exactly like presentation.ts. Keep it free of React and antd.

export type EditorRef = { kind: string; id: string };
export type CandidateHint = { kind: string; id: string; label: string };
export type RuleAtom = { kind: string; value: string };
export type Classification = { id: string; name: string; ruleSetIds: string[]; isFinal: boolean };
export type DNSRequirement = { id: string; name: string };
export type DNSResolver = {
  id: string;
  name: string;
  protocol: string;
  address: string;
  bootstrapId?: string;
  requirementId: string;
};
export type DNSMatch = { ruleSetId: string; resolverId: string };
export type DNSPolicyShape = {
  name: string;
  defaultResolverId: string;
  requirements: DNSRequirement[];
  resolvers: DNSResolver[];
  matches: DNSMatch[];
};
export type RuleSetOption = { id: string; name: string };

export const GROUP_MODES = ['fixed', 'select', 'urltest'] as const;
export const DNS_PROTOCOLS = ['udp', 'tcp', 'tls', 'https'] as const;

const RULE_LABEL_BY_KIND: Record<string, string> = {
  domain: 'DOMAIN', suffix: 'DOMAIN-SUFFIX', keyword: 'DOMAIN-KEYWORD', cidr: 'IP-CIDR',
};
const RULE_KIND_BY_LABEL: Record<string, string> = {
  DOMAIN: 'domain', 'DOMAIN-SUFFIX': 'suffix', 'DOMAIN-KEYWORD': 'keyword', 'IP-CIDR': 'cidr', 'IP-CIDR6': 'cidr',
};

function fail(message: string): never {
  throw new Error(message);
}

function asRecord(value: unknown, label: string): Record<string, unknown> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) fail(`${label}必须是 JSON 对象。`);
  return value as Record<string, unknown>;
}

function parseJsonDocument(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch (error) {
    fail('JSON 格式无效：' + (error instanceof Error ? error.message : String(error)));
  }
}

function requireName(value: unknown, label: string): string {
  if (typeof value !== 'string' || !value.trim()) fail(`${label}名称不能为空。`);
  return value.trim();
}

function requireString(value: unknown, label: string): string {
  if (typeof value !== 'string' || !value.trim()) fail(`${label}不能为空。`);
  return value.trim();
}

function ensureUnique(ids: string[], label: string) {
  const seen = new Set<string>();
  for (const id of ids) {
    if (seen.has(id)) fail(`${label}「${id}」重复。`);
    seen.add(id);
  }
}

function sameRef(left: EditorRef, right: EditorRef) {
  return left.kind === right.kind && left.id === right.id;
}

function uniqueById(candidates: CandidateHint[]) {
  const seen = new Set<string>();
  return candidates.filter((candidate) => {
    if (seen.has(candidate.id)) return false;
    seen.add(candidate.id);
    return true;
  });
}

function resolveRef(raw: unknown, candidates: CandidateHint[], label: string): EditorRef {
  const record = asRecord(raw, label);
  const kind = typeof record.kind === 'string' ? record.kind.trim() : '';
  if (!kind) fail(`${label}缺少 kind。`);
  const id = typeof record.id === 'string' ? record.id.trim() : '';
  if (id) return { kind, id };
  const name = typeof record.name === 'string' ? record.name.trim() : '';
  if (!name) fail(`${label}需要提供 id 或 name。`);
  const matches = uniqueById(candidates).filter((candidate) => candidate.kind === kind && candidate.label === name);
  if (!matches.length) fail(`找不到名为「${name}」的候选${label}。`);
  if (matches.length > 1) fail(`候选「${name}」不唯一，请改用 id 指定${label}。`);
  return { kind, id: matches[0].id };
}

function renderRef(ref: EditorRef, candidates: CandidateHint[]) {
  const match = candidates.find((candidate) => candidate.id === ref.id && candidate.kind === ref.kind);
  return match ? { kind: ref.kind, id: ref.id, name: match.label } : { kind: ref.kind, id: ref.id };
}

// ---------------------------------------------------------------------------
// Reorder
// ---------------------------------------------------------------------------

/** Move one item so that it occupies `toIndex` in the resulting array. */
export function reorderItems<T>(items: T[], fromIndex: number, toIndex: number): T[] {
  const next = items.slice();
  if (fromIndex < 0 || fromIndex >= next.length) return next;
  const target = Math.max(0, Math.min(next.length - 1, toIndex));
  const [moved] = next.splice(fromIndex, 1);
  next.splice(target, 0, moved);
  return next;
}

// ---------------------------------------------------------------------------
// Proxy group
// ---------------------------------------------------------------------------

export type GroupJson = {
  name: string;
  mode: string;
  selected: EditorRef | null;
  members: EditorRef[];
};

export function serializeGroupJson(
  value: { name: string; mode: string; selected?: EditorRef | null; members?: EditorRef[] | null },
  candidates: CandidateHint[] = [],
): string {
  return JSON.stringify({
    name: value.name,
    mode: value.mode,
    selected: value.selected ? renderRef(value.selected, candidates) : null,
    members: (value.members ?? []).map((ref) => renderRef(ref, candidates)),
  }, null, 2);
}

export function parseGroupJson(text: string, candidates: CandidateHint[] = []): GroupJson {
  const document = asRecord(parseJsonDocument(text), '代理组');
  const name = requireName(document.name, '代理组');
  let mode = 'select';
  if (document.mode !== undefined) {
    if (typeof document.mode !== 'string' || !(GROUP_MODES as readonly string[]).includes(document.mode)) {
      fail('选择方式必须是 fixed、select 或 urltest。');
    }
    mode = document.mode;
  }
  if (!Array.isArray(document.members)) fail('members 必须是数组。');
  const members = document.members.map((raw) => resolveRef(raw, candidates, '成员'));
  for (let index = 0; index < members.length; index++) {
    for (let other = index + 1; other < members.length; other++) {
      if (sameRef(members[index], members[other])) fail('成员「' + members[index].id + '」重复。');
    }
  }
  let selected: EditorRef | null = null;
  if (document.selected !== undefined && document.selected !== null) {
    selected = resolveRef(document.selected, candidates, '固定出口');
    if (!members.some((member) => sameRef(member, selected!))) fail('固定出口必须是已添加的成员。');
  }
  if (mode !== 'fixed') selected = null;
  return { name, mode, selected, members };
}

// ---------------------------------------------------------------------------
// Rule sets
// ---------------------------------------------------------------------------

export type RuleSetJson = { name: string; members: EditorRef[] };

export function serializeRuleSetJson(
  value: { name: string; members?: EditorRef[] | null },
  candidates: CandidateHint[] = [],
): string {
  return JSON.stringify({
    name: value.name,
    members: (value.members ?? []).map((ref) => renderRef(ref, candidates)),
  }, null, 2);
}

export function parseRuleSetJson(text: string, candidates: CandidateHint[] = []): RuleSetJson {
  const document = asRecord(parseJsonDocument(text), '规则集');
  const name = requireName(document.name, '规则集');
  if (!Array.isArray(document.members)) fail('members 必须是数组。');
  const members = document.members.map((raw) => resolveRef(raw, candidates, '成员'));
  for (let index = 0; index < members.length; index++) {
    for (let other = index + 1; other < members.length; other++) {
      if (sameRef(members[index], members[other])) fail('成员「' + members[index].id + '」重复。');
    }
  }
  return { name, members };
}

// ---------------------------------------------------------------------------
// Rule node atoms and rules
// ---------------------------------------------------------------------------

export function ruleAtomLabel(atom: RuleAtom): string {
  if (atom.kind === 'cidr' && atom.value.includes(':')) return 'IP-CIDR6';
  return RULE_LABEL_BY_KIND[atom.kind] ?? atom.kind.toUpperCase();
}

export function atomToRuleLine(atom: RuleAtom): string {
  return ruleAtomLabel(atom) + ',' + atom.value;
}

/** Parse Mihomo/Clash style `TYPE,value` lines. Blank lines and `#` comments are skipped. */
export function parseRuleLines(text: string): RuleAtom[] {
  const atoms: RuleAtom[] = [];
  String(text ?? '').split(/\r?\n/).forEach((raw, index) => {
    const line = raw.trim();
    if (!line || line.startsWith('#')) return;
    const parts = line.split(',').map((part) => part.trim());
    if (parts.length !== 2 || !parts[0] || !parts[1]) fail(`第 ${index + 1} 行：请使用「类型,值」，每行一条。`);
    const kind = RULE_KIND_BY_LABEL[parts[0].toUpperCase()];
    if (!kind) fail(`第 ${index + 1} 行：未知规则类型「${parts[0]}」。`);
    atoms.push({ kind, value: parts[1] });
  });
  return atoms;
}

export type RuleNodeJson = { name: string; atoms: RuleAtom[] };

export function serializeRuleNodeJson(value: { name?: string; atoms?: RuleAtom[] | null }): string {
  return JSON.stringify({
    name: value.name ?? '',
    rules: (value.atoms ?? []).map(atomToRuleLine),
  }, null, 2);
}

export function parseRuleNodeJson(text: string): RuleNodeJson {
  const source = String(text ?? '').trim();
  if (!source) fail('规则内容为空。');
  if (source.startsWith('{') || source.startsWith('[')) {
    const document = parseJsonDocument(source);
    if (Array.isArray(document)) return { name: '', atoms: ruleStringsToAtoms(document) };
    const record = asRecord(document, '规则节点');
    const name = typeof record.name === 'string' ? record.name : '';
    if (!Array.isArray(record.rules)) fail('rules 必须是字符串数组。');
    return { name, atoms: ruleStringsToAtoms(record.rules) };
  }
  // Fallback: the user pasted raw rule lines instead of JSON.
  return { name: '', atoms: parseRuleLines(source) };
}

function ruleStringsToAtoms(rules: unknown[]): RuleAtom[] {
  const lines = rules.map((rule, index) => {
    if (typeof rule !== 'string' || !rule.trim()) fail(`第 ${index + 1} 条规则必须是非空字符串。`);
    return rule;
  });
  return parseRuleLines(lines.join('\n'));
}

// ---------------------------------------------------------------------------
// Routing policy
// ---------------------------------------------------------------------------

export type RoutingJson = { name: string; classifications: Classification[] };

export function serializeRoutingJson(
  value: { name: string; classifications?: Classification[] | null },
): string {
  return JSON.stringify({
    name: value.name,
    classifications: (value.classifications ?? []).map((row) => {
      const record: Record<string, unknown> = { name: row.name, isFinal: Boolean(row.isFinal), ruleSetIds: row.ruleSetIds ?? [] };
      if (row.id) record.id = row.id;
      return record;
    }),
  }, null, 2);
}

function resolveRuleSetToken(token: unknown, ruleSets: RuleSetOption[]): string {
  if (typeof token !== 'string' || !token.trim()) fail('规则集引用必须是非空字符串。');
  const value = token.trim();
  if (ruleSets.some((set) => set.id === value)) return value;
  const byName = ruleSets.filter((set) => set.name === value);
  if (byName.length === 1) return byName[0].id;
  if (byName.length > 1) fail(`规则集「${value}」不唯一，请改用 id。`);
  fail(`找不到规则集「${value}」。`);
}

export function parseRoutingJson(
  text: string,
  context: { ruleSets?: RuleSetOption[]; existing?: Classification[] } = {},
): RoutingJson {
  const document = asRecord(parseJsonDocument(text), '分流策略');
  const name = requireName(document.name, '分流策略');
  if (!Array.isArray(document.classifications)) fail('classifications 必须是数组。');
  const ruleSets = context.ruleSets ?? [];
  const byName = new Map((context.existing ?? []).map((row) => [row.name, row]));
  const rows = document.classifications.map((raw, index): Classification => {
    const record = asRecord(raw, `分类 ${index + 1}`);
    const rowName = requireName(record.name, `分类 ${index + 1}`);
    const id = typeof record.id === 'string' && record.id.trim() ? record.id.trim() : byName.get(rowName)?.id ?? '';
    const tokens: unknown[] = [];
    if (record.ruleSetIds !== undefined) {
      if (!Array.isArray(record.ruleSetIds)) fail(`分类「${rowName}」的 ruleSetIds 必须是数组。`);
      tokens.push(...record.ruleSetIds);
    }
    if (record.ruleSets !== undefined) {
      if (!Array.isArray(record.ruleSets)) fail(`分类「${rowName}」的 ruleSets 必须是数组。`);
      tokens.push(...record.ruleSets);
    }
    const ruleSetIds: string[] = [];
    for (const token of tokens) {
      const id = resolveRuleSetToken(token, ruleSets);
      if (!ruleSetIds.includes(id)) ruleSetIds.push(id);
    }
    return { id, name: rowName, ruleSetIds, isFinal: record.isFinal === true };
  });
  const finals = rows.filter((row) => row.isFinal);
  if (finals.length !== 1) fail('必须且只能有一个 isFinal: true 的末尾兜底分类。');
  const ordered = [...rows.filter((row) => !row.isFinal), finals[0]];
  const ids = ordered.map((row) => row.id).filter(Boolean);
  ensureUnique(ids, '分类 id');
  return { name, classifications: ordered };
}

// ---------------------------------------------------------------------------
// DNS policy
// ---------------------------------------------------------------------------

export function serializeDNSJson(value: DNSPolicyShape): string {
  return JSON.stringify({
    name: value.name,
    defaultResolverId: value.defaultResolverId || '',
    requirements: (value.requirements ?? []).map((row) => ({ id: row.id, name: row.name })),
    resolvers: (value.resolvers ?? []).map((row) => {
      const record: Record<string, unknown> = {
        id: row.id, name: row.name, protocol: row.protocol, address: row.address, requirementId: row.requirementId,
      };
      if (row.bootstrapId) record.bootstrapId = row.bootstrapId;
      return record;
    }),
    matches: (value.matches ?? []).map((row) => ({ ruleSetId: row.ruleSetId, resolverId: row.resolverId })),
  }, null, 2);
}

export function parseDNSJson(text: string, context: { ruleSets?: RuleSetOption[] } = {}): DNSPolicyShape {
  const document = asRecord(parseJsonDocument(text), 'DNS 策略');
  const name = requireName(document.name, 'DNS 策略');
  if (document.requirements !== undefined && !Array.isArray(document.requirements)) fail('requirements 必须是数组。');
  const requirements: DNSRequirement[] = (document.requirements as unknown[] | undefined ?? []).map((raw, index) => {
    const record = asRecord(raw, `逻辑出口 ${index + 1}`);
    return { id: requireString(record.id, `逻辑出口 ${index + 1} 的 id`), name: requireName(record.name, `逻辑出口 ${index + 1}`) };
  });
  ensureUnique(requirements.map((row) => row.id), '逻辑出口 id');
  if (document.resolvers !== undefined && !Array.isArray(document.resolvers)) fail('resolvers 必须是数组。');
  const resolvers: DNSResolver[] = (document.resolvers as unknown[] | undefined ?? []).map((raw, index) => {
    const record = asRecord(raw, `解析器 ${index + 1}`);
    const id = requireString(record.id, `解析器 ${index + 1} 的 id`);
    const protocol = typeof record.protocol === 'string' ? record.protocol : 'udp';
    if (!(DNS_PROTOCOLS as readonly string[]).includes(protocol)) {
      fail(`解析器「${id}」的协议必须是 udp、tcp、tls 或 https。`);
    }
    const requirementId = requireString(record.requirementId, `解析器「${id}」的逻辑出口`);
    if (!requirements.some((row) => row.id === requirementId)) fail(`解析器「${id}」引用了不存在的逻辑出口。`);
    const resolver: DNSResolver = {
      id,
      name: typeof record.name === 'string' ? record.name : '',
      protocol,
      address: typeof record.address === 'string' ? record.address : '',
      requirementId,
    };
    if (typeof record.bootstrapId === 'string' && record.bootstrapId.trim()) resolver.bootstrapId = record.bootstrapId.trim();
    return resolver;
  });
  ensureUnique(resolvers.map((row) => row.id), '解析器 id');
  for (const resolver of resolvers) {
    if (resolver.bootstrapId && !resolvers.some((row) => row.id === resolver.bootstrapId)) {
      fail(`解析器「${resolver.id}」的引导解析器不存在。`);
    }
  }
  const defaultResolverId = typeof document.defaultResolverId === 'string' ? document.defaultResolverId.trim() : '';
  if (defaultResolverId && !resolvers.some((row) => row.id === defaultResolverId)) fail('默认解析器不存在。');
  if (document.matches !== undefined && !Array.isArray(document.matches)) fail('matches 必须是数组。');
  const matches: DNSMatch[] = (document.matches as unknown[] | undefined ?? []).map((raw, index) => {
    const record = asRecord(raw, `域名匹配 ${index + 1}`);
    const token = record.ruleSetId ?? record.ruleSet;
    const ruleSetId = resolveRuleSetToken(token, context.ruleSets ?? []);
    const resolverId = requireString(record.resolverId, `域名匹配 ${index + 1} 的解析器`);
    if (!resolvers.some((row) => row.id === resolverId)) fail(`域名匹配 ${index + 1} 引用了不存在的解析器。`);
    return { ruleSetId, resolverId };
  });
  return { name, defaultResolverId, requirements, resolvers, matches };
}

// ---------------------------------------------------------------------------
// Manual nodes (URI list)
// ---------------------------------------------------------------------------

export function serializeManualUrisJson(uris: string[]): string {
  return JSON.stringify({ uris }, null, 2);
}

export function parseManualUrisJson(text: string): { uris: string[] } {
  const source = String(text ?? '').trim();
  if (!source) fail('节点链接列表为空。');
  const document = parseJsonDocument(source);
  const list = Array.isArray(document) ? document : asRecord(document, '节点链接').uris;
  if (!Array.isArray(list)) fail('uris 必须是字符串数组。');
  const uris = list.map((value, index) => {
    if (typeof value !== 'string' || !value.trim()) fail(`第 ${index + 1} 个节点链接无效。`);
    return value.trim();
  });
  if (!uris.length) fail('节点链接列表为空。');
  return { uris };
}
